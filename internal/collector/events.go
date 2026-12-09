package collector

import (
	"fmt"
	"strconv"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/towolf/fronius-exporter/internal/solarapi"
)

type eventKey struct {
	code     string
	eventID  string
	label    string
	sourceID string
	severity string
}

func (c *Collector) emitInternalEvents(ch chan<- prometheus.Metric, events []solarapi.InternalEvent) {
	c.eventMu.Lock()
	defer c.eventMu.Unlock()

	activeByKey := make(map[eventKey]bool)
	currentUUIDs := make(map[string]struct{}, len(events))

	for _, ev := range events {
		k := eventKey{
			code:     ev.Code,
			eventID:  strconv.FormatUint(ev.EventID, 10),
			label:    ev.Label,
			sourceID: strconv.FormatUint(ev.SourceID, 10),
			severity: strconv.Itoa(ev.Severity),
		}
		c.knownEvents[k] = struct{}{}

		uid := ev.UUID
		if uid == "" {
			uid = fmt.Sprintf("%s|%s|%d", k.code, k.sourceID, ev.Timestamp)
		}
		currentUUIDs[uid] = struct{}{}
		if _, seen := c.seenEventUUIDs[uid]; !seen {
			c.seenEventUUIDs[uid] = struct{}{}
			c.eventOccurrencesMap[k]++
		}
		if ev.Timestamp > c.eventLastTSMap[k] {
			c.eventLastTSMap[k] = ev.Timestamp
		}
		if ev.IsActive() {
			activeByKey[k] = true
		}
	}

	// Keep seenEventUUIDs bounded over long uptimes once old ring-buffer entries roll off.
	if len(c.seenEventUUIDs) > 2000 {
		c.seenEventUUIDs = currentUUIDs
	}

	activeCount := 0.0
	for k := range c.knownEvents {
		activeVal := 0.0
		if activeByKey[k] {
			activeVal = 1.0
			activeCount++
		}
		ch <- prometheus.MustNewConstMetric(c.eventActive, prometheus.GaugeValue, activeVal, k.code, k.eventID, k.label, k.sourceID, k.severity)
		ch <- prometheus.MustNewConstMetric(c.eventOccurrences, prometheus.CounterValue, c.eventOccurrencesMap[k], k.code, k.eventID, k.label, k.sourceID, k.severity)
		if ts := c.eventLastTSMap[k]; ts > 0 {
			ch <- prometheus.MustNewConstMetric(c.eventLastTS, prometheus.GaugeValue, float64(ts), k.code, k.eventID, k.label, k.sourceID, k.severity)
		}
	}
	ch <- prometheus.MustNewConstMetric(c.eventsActiveCnt, prometheus.GaugeValue, activeCount)
}
