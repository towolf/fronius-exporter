package modbusclient

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"sync"
	"time"

	"github.com/simonvetter/modbus"
)

const maxRegistersPerRead = 124

// Options configures a Fronius Modbus TCP SunSpec client.
type Options struct {
	Addr           string
	Timeout        time.Duration
	BaseAddress    uint16
	InverterUnitID uint8
	MeterUnitIDs   []uint8
	Logger         *slog.Logger
}

// Client manages SunSpec Modbus TCP communication with a Fronius inverter and its meters.
type Client struct {
	opts   Options
	logger *slog.Logger

	mu        sync.Mutex
	reader    RegisterReader
	tcpClient *modbus.ModbusClient
	connected bool
	models    map[uint8][]ModelBlock
}

// New creates a new Modbus TCP client. The TCP connection is opened lazily on first scrape.
func New(opts Options) (*Client, error) {
	if opts.Logger == nil {
		opts.Logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	if opts.Timeout <= 0 {
		opts.Timeout = 5 * time.Second
	}
	if opts.InverterUnitID == 0 {
		opts.InverterUnitID = 1
	}

	mc, err := modbus.NewClient(&modbus.ClientConfiguration{
		URL:     "tcp://" + opts.Addr,
		Timeout: opts.Timeout,
	})
	if err != nil {
		return nil, fmt.Errorf("create modbus client for %s: %w", opts.Addr, err)
	}
	if err := mc.SetEncoding(modbus.BIG_ENDIAN, modbus.HIGH_WORD_FIRST); err != nil {
		return nil, fmt.Errorf("set modbus encoding: %w", err)
	}

	c := &Client{
		opts:      opts,
		logger:    opts.Logger,
		tcpClient: mc,
		models:    make(map[uint8][]ModelBlock),
	}
	r := &tcpRegisterReader{client: c}
	c.reader = r
	return c, nil
}

// NewWithReader constructs a Client backed by a custom RegisterReader (for unit tests).
func NewWithReader(opts Options, reader RegisterReader) *Client {
	if opts.Logger == nil {
		opts.Logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	if opts.InverterUnitID == 0 {
		opts.InverterUnitID = 1
	}
	return &Client{
		opts:   opts,
		logger: opts.Logger,
		reader: reader,
		models: make(map[uint8][]ModelBlock),
	}
}

// Close closes any active Modbus TCP socket.
func (c *Client) Close() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.tcpClient != nil && c.connected {
		c.connected = false
		return c.tcpClient.Close()
	}
	return nil
}

// Scrape reads all supported SunSpec models from the inverter and configured Smart Meters.
func (c *Client) Scrape(ctx context.Context) *Snapshot {
	c.mu.Lock()
	defer c.mu.Unlock()

	snap := &Snapshot{
		MeterErrors: make(map[uint8]error),
	}

	if tr, ok := c.reader.(*tcpRegisterReader); ok {
		tr.ctx = ctx
		defer func() { tr.ctx = nil }()
	}

	if err := ctx.Err(); err != nil {
		snap.InverterErr = err
		return snap
	}

	inv, err := c.scrapeInverterLocked(ctx, c.opts.InverterUnitID)
	if err != nil {
		snap.InverterErr = err
		c.logger.Warn("Modbus inverter scrape failed", "unit_id", c.opts.InverterUnitID, "err", err)
	} else {
		snap.Inverter = inv
	}

	for _, unitID := range c.opts.MeterUnitIDs {
		if err := ctx.Err(); err != nil {
			snap.MeterErrors[unitID] = err
			break
		}
		meter, err := c.scrapeMeterLocked(ctx, unitID)
		if err != nil {
			snap.MeterErrors[unitID] = err
			c.logger.Debug("Modbus meter scrape failed", "unit_id", unitID, "err", err)
			continue
		}
		snap.Meters = append(snap.Meters, *meter)
	}

	return snap
}

func (c *Client) getOrDiscoverModelsLocked(unitID uint8) ([]ModelBlock, error) {
	if blocks, ok := c.models[unitID]; ok && len(blocks) > 0 {
		return blocks, nil
	}
	blocks, err := DiscoverModels(c.reader, unitID, c.opts.BaseAddress)
	if err != nil {
		return nil, err
	}
	c.models[unitID] = blocks
	ids := make([]uint16, 0, len(blocks))
	for _, b := range blocks {
		ids = append(ids, b.ID)
	}
	c.logger.Info("Discovered SunSpec models", "unit_id", unitID, "models", ids)
	return blocks, nil
}

func (c *Client) scrapeInverterLocked(ctx context.Context, unitID uint8) (*InverterData, error) {
	_, wasCached := c.models[unitID]
	data, err := c.readInverterOnceLocked(ctx, unitID, wasCached)
	if errors.Is(err, ErrModelMapChanged) {
		c.logger.Info("SunSpec model map changed, re-discovering", "unit_id", unitID, "err", err)
		delete(c.models, unitID)
		return c.readInverterOnceLocked(ctx, unitID, false)
	}
	return data, err
}

func (c *Client) readInverterOnceLocked(ctx context.Context, unitID uint8, cached bool) (*InverterData, error) {
	blocks, err := c.getOrDiscoverModelsLocked(unitID)
	if err != nil {
		return nil, err
	}

	inv := &InverterData{UnitID: unitID}
	for _, b := range blocks {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if !isSupportedInverterModel(b.ID) {
			continue
		}
		regs, err := ReadModelBlock(c.reader, unitID, b)
		if err != nil {
			if errors.Is(err, ErrModelMapChanged) {
				return nil, err
			}
			// A cached block returning Illegal Data Address indicates the register map
			// shrank or shifted (e.g. float <-> int+SF mode switch or removed optional model).
			if cached && errors.Is(err, modbus.ErrIllegalDataAddress) {
				return nil, fmt.Errorf("%w: %w", ErrModelMapChanged, err)
			}
			// Model 1 and main Inverter model failures are fatal for this scrape;
			// optional extension models log a warning and continue.
			if b.ID == 1 || (b.ID >= 101 && b.ID <= 103) || (b.ID >= 111 && b.ID <= 113) {
				return nil, fmt.Errorf("read model %d (unit %d): %w", b.ID, unitID, err)
			}
			c.logger.Warn("Skipping unreadable optional SunSpec model", "unit_id", unitID, "model", b.ID, "err", err)
			continue
		}

		switch b.ID {
		case 1:
			inv.Common, err = ParseCommonModel(regs)
		case 101, 102, 103:
			inv.Inverter, err = ParseInverterIntModel(regs)
		case 111, 112, 113:
			inv.Inverter, err = ParseInverterFloatModel(regs)
		case 120:
			inv.Nameplate, err = ParseNameplateModel(regs)
		case 122:
			inv.ExtendedStatus, err = ParseExtendedStatusModel(regs)
		case 123:
			inv.Controls, err = ParseControlsModel(regs)
		case 124:
			inv.Storage, err = ParseStorageModel(regs)
		case 160:
			inv.MPPT, err = ParseMPPTModel(regs)
		}
		if err != nil {
			c.logger.Warn("Failed to parse SunSpec model", "unit_id", unitID, "model", b.ID, "err", err)
		}
	}

	if inv.Inverter == nil {
		return nil, fmt.Errorf("no SunSpec inverter model (101-103/111-113) found on unit %d", unitID)
	}
	return inv, nil
}

func (c *Client) scrapeMeterLocked(ctx context.Context, unitID uint8) (*MeterData, error) {
	_, wasCached := c.models[unitID]
	data, err := c.readMeterOnceLocked(ctx, unitID, wasCached)
	if errors.Is(err, ErrModelMapChanged) {
		c.logger.Info("SunSpec meter model map changed, re-discovering", "unit_id", unitID, "err", err)
		delete(c.models, unitID)
		return c.readMeterOnceLocked(ctx, unitID, false)
	}
	return data, err
}

func (c *Client) readMeterOnceLocked(ctx context.Context, unitID uint8, cached bool) (*MeterData, error) {
	blocks, err := c.getOrDiscoverModelsLocked(unitID)
	if err != nil {
		return nil, err
	}

	md := &MeterData{UnitID: unitID}
	for _, b := range blocks {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if !isSupportedMeterModel(b.ID) {
			continue
		}
		regs, err := ReadModelBlock(c.reader, unitID, b)
		if err != nil {
			if cached && errors.Is(err, modbus.ErrIllegalDataAddress) {
				return nil, fmt.Errorf("%w: %w", ErrModelMapChanged, err)
			}
			return nil, err
		}
		switch b.ID {
		case 1:
			md.Common, err = ParseCommonModel(regs)
		case 201, 202, 203, 204:
			md.Meter, err = ParseMeterIntModel(regs)
		case 211, 212, 213, 214:
			md.Meter, err = ParseMeterFloatModel(regs)
		}
		if err != nil {
			c.logger.Warn("Failed to parse SunSpec meter model", "unit_id", unitID, "model", b.ID, "err", err)
		}
	}

	if md.Meter == nil {
		return nil, fmt.Errorf("no SunSpec meter model (201-204/211-214) found on unit %d", unitID)
	}
	return md, nil
}

func isSupportedInverterModel(id uint16) bool {
	switch id {
	case 1, 101, 102, 103, 111, 112, 113, 120, 122, 123, 124, 160:
		return true
	default:
		return false
	}
}

func isSupportedMeterModel(id uint16) bool {
	switch id {
	case 1, 201, 202, 203, 204, 211, 212, 213, 214:
		return true
	default:
		return false
	}
}

// tcpRegisterReader implements RegisterReader with automatic chunking and reconnect-on-transport-error.
// Callers must hold client.mu.
type tcpRegisterReader struct {
	client *Client
	ctx    context.Context
}

func (r *tcpRegisterReader) ReadHoldingRegisters(unitID uint8, addr uint16, quantity uint16) ([]uint16, error) {
	if quantity == 0 {
		return nil, nil
	}
	out := make([]uint16, 0, quantity)
	remaining := quantity
	cur := addr
	for remaining > 0 {
		if r.ctx != nil {
			if err := r.ctx.Err(); err != nil {
				return nil, err
			}
		}
		chunk := remaining
		if chunk > maxRegistersPerRead {
			chunk = maxRegistersPerRead
		}
		regs, err := r.readChunkWithRetry(unitID, cur, chunk)
		if err != nil {
			return nil, err
		}
		out = append(out, regs...)
		cur += chunk
		remaining -= chunk
	}
	return out, nil
}

func (r *tcpRegisterReader) readChunkWithRetry(unitID uint8, addr uint16, quantity uint16) ([]uint16, error) {
	for attempt := 0; attempt < 2; attempt++ {
		if r.ctx != nil {
			if err := r.ctx.Err(); err != nil {
				return nil, err
			}
		}
		if err := r.ensureConnected(); err != nil {
			return nil, err
		}
		if err := r.client.tcpClient.SetUnitId(unitID); err != nil {
			return nil, err
		}
		regs, err := r.client.tcpClient.ReadRegisters(addr, quantity, modbus.HOLDING_REGISTER)
		if err == nil {
			return regs, nil
		}
		if isModbusProtocolException(err) {
			return nil, err
		}
		// Transport error: close and retry once.
		r.client.logger.Debug("Modbus transport error, reconnecting", "addr", addr, "unit_id", unitID, "attempt", attempt+1, "err", err)
		_ = r.client.tcpClient.Close()
		r.client.connected = false
		if attempt == 1 {
			return nil, err
		}
	}
	return nil, errors.New("unreachable")
}

func (r *tcpRegisterReader) ensureConnected() error {
	if r.client.connected {
		return nil
	}
	if err := r.client.tcpClient.Open(); err != nil {
		return fmt.Errorf("connect modbus tcp://%s: %w", r.client.opts.Addr, err)
	}
	r.client.connected = true
	return nil
}

func isModbusProtocolException(err error) bool {
	return errors.Is(err, modbus.ErrIllegalFunction) ||
		errors.Is(err, modbus.ErrIllegalDataAddress) ||
		errors.Is(err, modbus.ErrIllegalDataValue) ||
		errors.Is(err, modbus.ErrServerDeviceFailure) ||
		errors.Is(err, modbus.ErrAcknowledge) ||
		errors.Is(err, modbus.ErrServerDeviceBusy) ||
		errors.Is(err, modbus.ErrMemoryParityError) ||
		errors.Is(err, modbus.ErrGWPathUnavailable) ||
		errors.Is(err, modbus.ErrGWTargetFailedToRespond)
}
