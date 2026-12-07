package solarapi

import (
	"crypto/md5"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"
	"sync"
)

type digestChallenge struct {
	realm     string
	nonce     string
	qop       string
	algorithm string
	opaque    string
}

type digestAuth struct {
	username string
	password string

	mu        sync.Mutex
	challenge *digestChallenge
	nc        uint32
}

func newDigestAuth(username, password string) *digestAuth {
	return &digestAuth{
		username: username,
		password: password,
	}
}

// cachedHeader builds an Authorization header using the cached challenge, if any.
func (d *digestAuth) cachedHeader(method, uri string) (string, bool) {
	d.mu.Lock()
	if d.challenge == nil {
		d.mu.Unlock()
		return "", false
	}
	ch := *d.challenge
	d.nc++
	nc := d.nc
	d.mu.Unlock()

	hdr, err := buildDigestHeader(d.username, d.password, method, uri, ch, nc)
	if err != nil {
		return "", false
	}
	return hdr, true
}

// updateChallenge parses a Digest challenge header, stores it, and returns an Authorization header.
func (d *digestAuth) updateChallenge(headerValue, method, uri string) (string, error) {
	ch, err := parseDigestChallenge(headerValue)
	if err != nil {
		return "", err
	}
	d.mu.Lock()
	d.challenge = &ch
	d.nc = 1
	nc := d.nc
	d.mu.Unlock()

	return buildDigestHeader(d.username, d.password, method, uri, ch, nc)
}

func (d *digestAuth) clear() {
	d.mu.Lock()
	d.challenge = nil
	d.nc = 0
	d.mu.Unlock()
}

// parseDigestChallenge parses a Digest challenge from X-WWW-Authenticate or WWW-Authenticate, e.g.:
//
//	Digest algorithm="SHA256", qop="auth", realm="Webinterface area", nonce="5451636252647463"
func parseDigestChallenge(header string) (digestChallenge, error) {
	s := strings.TrimSpace(header)
	if len(s) < 7 || !strings.EqualFold(s[:7], "Digest ") {
		return digestChallenge{}, fmt.Errorf("unsupported auth scheme in challenge %q", header)
	}
	s = strings.TrimSpace(s[7:])

	params := make(map[string]string)
	for len(s) > 0 {
		// Skip leading separators/whitespace.
		s = strings.TrimLeft(s, " \t,")
		if len(s) == 0 {
			break
		}
		eq := strings.IndexByte(s, '=')
		if eq <= 0 {
			break
		}
		key := strings.ToLower(strings.TrimSpace(s[:eq]))
		s = strings.TrimLeft(s[eq+1:], " \t")

		var val string
		if len(s) > 0 && s[0] == '"' {
			s = s[1:]
			var b strings.Builder
			escaped := false
			closed := false
			for i := 0; i < len(s); i++ {
				if escaped {
					b.WriteByte(s[i])
					escaped = false
					continue
				}
				if s[i] == '\\' {
					escaped = true
					continue
				}
				if s[i] == '"' {
					s = s[i+1:]
					closed = true
					break
				}
				b.WriteByte(s[i])
			}
			if !closed {
				s = ""
			}
			val = b.String()
		} else {
			comma := strings.IndexByte(s, ',')
			if comma < 0 {
				val = strings.TrimSpace(s)
				s = ""
			} else {
				val = strings.TrimSpace(s[:comma])
				s = s[comma+1:]
			}
		}
		params[key] = val
	}

	ch := digestChallenge{
		realm:     params["realm"],
		nonce:     params["nonce"],
		qop:       params["qop"],
		algorithm: params["algorithm"],
		opaque:    params["opaque"],
	}
	if ch.realm == "" || ch.nonce == "" {
		return digestChallenge{}, fmt.Errorf("digest challenge missing realm or nonce: %q", header)
	}
	return ch, nil
}

func buildDigestHeader(username, password, method, uri string, ch digestChallenge, nc uint32) (string, error) {
	hashFn, err := selectDigestHash(ch.algorithm)
	if err != nil {
		return "", err
	}

	ha1 := hashFn(username + ":" + ch.realm + ":" + password)
	ha2 := hashFn(method + ":" + uri)

	useQopAuth := hasQopOption(ch.qop, "auth")

	var parts []string
	parts = append(parts,
		fmt.Sprintf(`username="%s"`, escapeQuoted(username)),
		fmt.Sprintf(`realm="%s"`, escapeQuoted(ch.realm)),
		fmt.Sprintf(`nonce="%s"`, escapeQuoted(ch.nonce)),
		fmt.Sprintf(`uri="%s"`, escapeQuoted(uri)),
	)
	if ch.algorithm != "" {
		// Unquoted algorithm token is required by Fronius GEN24's nginx
		// (quoting algorithm="SHA256" triggers HTTP 400 Bad Request).
		parts = append(parts, fmt.Sprintf("algorithm=%s", ch.algorithm))
	}

	var response string
	if useQopAuth {
		cnonce, err := randomHex(8)
		if err != nil {
			return "", fmt.Errorf("generate cnonce: %w", err)
		}
		ncHex := fmt.Sprintf("%08x", nc)
		response = hashFn(ha1 + ":" + ch.nonce + ":" + ncHex + ":" + cnonce + ":auth:" + ha2)
		parts = append(parts,
			"qop=auth",
			fmt.Sprintf("nc=%s", ncHex),
			fmt.Sprintf(`cnonce="%s"`, cnonce),
			fmt.Sprintf(`response="%s"`, response),
		)
	} else {
		response = hashFn(ha1 + ":" + ch.nonce + ":" + ha2)
		parts = append(parts, fmt.Sprintf(`response="%s"`, response))
	}

	if ch.opaque != "" {
		parts = append(parts, fmt.Sprintf(`opaque="%s"`, escapeQuoted(ch.opaque)))
	}

	return "Digest " + strings.Join(parts, ", "), nil
}

func selectDigestHash(algorithm string) (func(string) string, error) {
	switch strings.ToUpper(strings.TrimSpace(algorithm)) {
	case "", "MD5":
		return func(s string) string {
			sum := md5.Sum([]byte(s))
			return hex.EncodeToString(sum[:])
		}, nil
	case "SHA256", "SHA-256":
		return func(s string) string {
			sum := sha256.Sum256([]byte(s))
			return hex.EncodeToString(sum[:])
		}, nil
	default:
		return nil, fmt.Errorf("unsupported digest algorithm %q", algorithm)
	}
}

func hasQopOption(qop, want string) bool {
	for _, opt := range strings.Split(qop, ",") {
		if strings.EqualFold(strings.TrimSpace(opt), want) {
			return true
		}
	}
	return false
}

func randomHex(nBytes int) (string, error) {
	buf := make([]byte, nBytes)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return hex.EncodeToString(buf), nil
}

func escapeQuoted(s string) string {
	s = strings.ReplaceAll(s, `\`, `\\`)
	s = strings.ReplaceAll(s, `"`, `\"`)
	return s
}
