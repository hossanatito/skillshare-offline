// Package license activates the app with a license key and checks, before
// every download, that the license allows it.
//
// The license server (license-server/ in this repository) answers with
// tokens signed by its Ed25519 key. The app holds only the public key, so it
// can tell a real answer from a forged one but can't make one. A token names
// the device it was issued to and, when fresh, echoes the random nonce the
// app sent, so a token copied from another computer or an answer recorded
// earlier is refused. Downloads are counted by the server, which refuses
// the one past the limit; the app can't count them itself.
package license

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
)

// Set at build time:
//
//	-X github.com/hossanatito/skillshare-offline/internal/license.ServerURL=https://…
//	-X github.com/hossanatito/skillshare-offline/internal/license.PublicKey=<base64>
//
// A build without them can't be activated, so it can't download.
var (
	ServerURL = ""
	PublicKey = ""
)

// Errors that say why the app can't be used.
var (
	ErrNotConfigured = errors.New("this build has no license server configured; download a release build")
	ErrNotActivated  = errors.New("the app isn't activated: enter your license key")
	ErrBadToken      = errors.New("the license server's answer could not be verified")
	ErrClockBehind   = errors.New("this computer's clock is behind; set the right time and try again")
)

// ServerError is an answer from the license server that refused something.
type ServerError struct {
	Status  int
	Code    string // "license_expired", "quota_exceeded", …
	Message string
	Quota   *Quota
}

func (e *ServerError) Error() string { return e.Message }

// IsFinal says the server refused the license itself, not just this one
// request: the stored activation is no good any more.
func (e *ServerError) IsFinal() bool {
	switch e.Code {
	case "invalid_key", "license_expired", "license_suspended", "license_revoked", "device_revoked", "not_activated":
		return true
	}
	return false
}

// Quota is how many downloads the license allows a period and how many it
// used. A nil Limit is no limit.
type Quota struct {
	Limit     *int   `json:"limit"`
	Period    string `json:"period"` // day, week, month, year or total
	Used      int    `json:"used"`
	Remaining *int   `json:"remaining"`
	ResetsAt  *int64 `json:"resets_at"` // ms since the epoch; nil for total
}

// Claims are what a token says, as signed by the server.
type Claims struct {
	V                int    `json:"v"`
	LicenseID        string `json:"lid"`
	Key              string `json:"key"`
	DeviceID         string `json:"did"`
	Customer         string `json:"customer"`
	Plan             string `json:"plan"`               // lifetime, daily, weekly, monthly, yearly, custom
	LicenseExpiresAt *int64 `json:"license_expires_at"` // ms; nil never
	MaxDevices       int    `json:"max_devices"`
	Quota            Quota  `json:"quota"`
	IssuedAt         int64  `json:"iat"` // ms, the server's clock
	Expires          int64  `json:"exp"` // ms: the app must check in again by then
	Nonce            string `json:"nonce"`
	Item             string `json:"item,omitempty"`
	Counted          bool   `json:"counted,omitempty"`
}

// Verify checks a token's signature with pub and returns its claims. It
// doesn't look at the device, the nonce or the time; see Manager.
func Verify(token string, pub ed25519.PublicKey) (Claims, error) {
	var c Claims
	payload, sig, ok := strings.Cut(token, ".")
	if !ok || len(pub) != ed25519.PublicKeySize {
		return c, ErrBadToken
	}
	rawSig, err := base64.RawURLEncoding.DecodeString(sig)
	if err != nil || !ed25519.Verify(pub, []byte(payload), rawSig) {
		return c, ErrBadToken
	}
	raw, err := base64.RawURLEncoding.DecodeString(payload)
	if err != nil || json.Unmarshal(raw, &c) != nil || c.V != 1 {
		return c, ErrBadToken
	}
	return c, nil
}

// Status is what the window and the command line show about the license.
type Status struct {
	// Configured says this build knows its license server.
	Configured bool `json:"configured"`
	// Active says the app may be used: it holds a valid, unexpired token.
	Active bool `json:"active"`
	// Key is the license key with all but its last group hidden, or "".
	Key       string `json:"key"`
	Customer  string `json:"customer"`
	Plan      string `json:"plan"`
	ExpiresAt int64  `json:"expiresAt"` // ms; 0 is never
	Quota     Quota  `json:"quota"`
	// CheckedAt is when the server last confirmed the license, in ms.
	CheckedAt int64 `json:"checkedAt"`
	// Problem says why the app can't be used, when it can't.
	Problem  string `json:"problem"`
	DeviceID string `json:"deviceId"`
}

// stored is what is kept on disk between runs.
type stored struct {
	Key   string `json:"key"`
	Token string `json:"token"`
	// Seen is the latest server time any token carried. A clock that is
	// earlier than it was turned back.
	Seen int64 `json:"seen"`
	// Problem is why the server last refused the license.
	Problem string `json:"problem,omitempty"`
	// Install is a random ID, the device's identity where the machine has
	// none to read.
	Install string `json:"install"`
}

// Options set up a Manager. Tests give their own; the app uses Default.
type Options struct {
	Server     string
	PublicKey  ed25519.PublicKey
	File       string // where the activation is kept
	MachineID  func() (string, error)
	DeviceName string
	OS         string
	Version    string
	HTTP       *http.Client
	Now        func() time.Time
}

// Manager keeps the app's activation and talks to the license server.
type Manager struct {
	o        Options
	deviceID string

	mu sync.Mutex
	st stored
}

// clockSlack is how far the clock may be behind the server's before it
// counts as turned back.
const clockSlack = time.Hour

// Default returns the Manager of this build, keeping its activation in the
// user's configuration folder.
func Default(version string) (*Manager, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return nil, err
	}
	var pub ed25519.PublicKey
	if PublicKey != "" {
		raw, err := base64.StdEncoding.DecodeString(PublicKey)
		if err != nil || len(raw) != ed25519.PublicKeySize {
			return nil, errors.New("this build's license public key is malformed")
		}
		pub = raw
	}
	host, _ := os.Hostname()
	return New(Options{
		Server:     ServerURL,
		PublicKey:  pub,
		File:       filepath.Join(dir, "skillshare-offline", "license.json"),
		MachineID:  machineID,
		DeviceName: host,
		OS:         runtime.GOOS + "/" + runtime.GOARCH,
		Version:    version,
	}), nil
}

// New makes a Manager and reads the activation it kept, if any.
func New(o Options) *Manager {
	if o.HTTP == nil {
		o.HTTP = &http.Client{Timeout: 20 * time.Second}
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.MachineID == nil {
		o.MachineID = func() (string, error) { return "", errors.New("no machine id") }
	}
	o.Server = strings.TrimRight(o.Server, "/")
	m := &Manager{o: o}
	if raw, err := os.ReadFile(o.File); err == nil {
		_ = json.Unmarshal(raw, &m.st)
	}
	if m.st.Install == "" {
		m.st.Install = randomString(18)
		_ = m.save()
	}
	m.deviceID = deviceID(o.MachineID, m.st.Install)
	return m
}

func (m *Manager) configured() bool {
	return m.o.Server != "" && len(m.o.PublicKey) == ed25519.PublicKeySize
}

// DeviceID is this computer's identity as the license server knows it.
func (m *Manager) DeviceID() string { return m.deviceID }

// Status says, without asking the server, whether the app may be used.
func (m *Manager) Status() Status {
	m.mu.Lock()
	defer m.mu.Unlock()
	s := Status{Configured: m.configured(), Key: mask(m.st.Key), DeviceID: m.deviceID}
	if !s.Configured {
		s.Problem = ErrNotConfigured.Error()
		return s
	}
	c, err := m.current()
	if c.LicenseID != "" {
		s.Customer, s.Plan, s.Quota, s.CheckedAt = c.Customer, c.Plan, c.Quota, c.IssuedAt
		if c.LicenseExpiresAt != nil {
			s.ExpiresAt = *c.LicenseExpiresAt
		}
	}
	if err != nil {
		s.Problem = err.Error()
		return s
	}
	s.Active = true
	return s
}

// current returns the stored token's claims if they still hold. The caller
// holds m.mu.
func (m *Manager) current() (Claims, error) {
	if m.st.Key == "" {
		return Claims{}, ErrNotActivated
	}
	if m.st.Token == "" {
		if m.st.Problem != "" {
			return Claims{}, errors.New(m.st.Problem)
		}
		return Claims{}, ErrNotActivated
	}
	c, err := Verify(m.st.Token, m.o.PublicKey)
	if err != nil || c.DeviceID != m.deviceID || c.Key != m.st.Key {
		return Claims{}, ErrNotActivated
	}
	now := m.o.Now().UnixMilli()
	if now < m.st.Seen-clockSlack.Milliseconds() {
		return c, ErrClockBehind
	}
	if c.LicenseExpiresAt != nil && now >= *c.LicenseExpiresAt {
		return c, errors.New("the license has expired")
	}
	if now >= c.Expires {
		return c, errors.New("the license needs to be checked again; connect to the internet")
	}
	return c, nil
}

// Activate activates this computer with key.
func (m *Manager) Activate(ctx context.Context, key string) (Status, error) {
	key = strings.ToUpper(strings.Join(strings.Fields(key), ""))
	if key == "" {
		return m.Status(), errors.New("enter a license key")
	}
	_, err := m.call(ctx, "activate", key, map[string]any{
		"device_name": m.o.DeviceName,
		"os":          m.o.OS,
	})
	return m.Status(), err
}

// Refresh asks the server whether the license still holds and keeps its
// fresh answer.
func (m *Manager) Refresh(ctx context.Context) (Status, error) {
	key, err := m.key()
	if err != nil {
		return m.Status(), err
	}
	_, err = m.call(ctx, "validate", key, nil)
	return m.Status(), err
}

// Require makes sure the app may be used, asking the server when the stored
// answer doesn't say so any more.
func (m *Manager) Require(ctx context.Context) error {
	if st := m.Status(); st.Active {
		return nil
	}
	_, err := m.Refresh(ctx)
	return err
}

// Consume asks the server to count a download of item, such as "class:123",
// and fails when the license doesn't allow it. The same item counts once a
// quota period.
func (m *Manager) Consume(ctx context.Context, item string) (Claims, error) {
	key, err := m.key()
	if err != nil {
		return Claims{}, err
	}
	c, err := m.call(ctx, "consume", key, map[string]any{"item": item})
	if err != nil {
		return c, err
	}
	if c.Item != item {
		return c, ErrBadToken
	}
	return c, nil
}

// Deactivate frees this computer's place on the license and forgets the key.
func (m *Manager) Deactivate(ctx context.Context) error {
	key, err := m.key()
	if err != nil {
		return err
	}
	_, err = m.post(ctx, "deactivate", key, nil)
	var se *ServerError
	if err != nil && !(errors.As(err, &se) && se.IsFinal()) {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.st.Key, m.st.Token, m.st.Problem = "", "", ""
	return m.save()
}

func (m *Manager) key() (string, error) {
	if !m.configured() {
		return "", ErrNotConfigured
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.st.Key == "" {
		return "", ErrNotActivated
	}
	return m.st.Key, nil
}

// call sends a request that is answered with a token, checks the token and
// keeps it.
func (m *Manager) call(ctx context.Context, action, key string, extra map[string]any) (Claims, error) {
	if !m.configured() {
		return Claims{}, ErrNotConfigured
	}
	nonce := randomString(24)
	if extra == nil {
		extra = map[string]any{}
	}
	extra["nonce"] = nonce
	raw, err := m.post(ctx, action, key, extra)
	if err != nil {
		var se *ServerError
		if errors.As(err, &se) && se.IsFinal() {
			m.mu.Lock()
			if action == "activate" && m.st.Key != key {
				// A wrong key typed in doesn't spoil a working activation.
			} else {
				m.st.Key, m.st.Token, m.st.Problem = key, "", se.Message
				_ = m.save()
			}
			m.mu.Unlock()
		}
		return Claims{}, err
	}
	var answer struct {
		Token string `json:"token"`
	}
	if json.Unmarshal(raw, &answer) != nil {
		return Claims{}, ErrBadToken
	}
	c, err := Verify(answer.Token, m.o.PublicKey)
	if err != nil {
		return Claims{}, err
	}
	if c.Nonce != nonce || c.DeviceID != m.deviceID || c.Key != key {
		return Claims{}, ErrBadToken
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.st.Key, m.st.Token, m.st.Problem = key, answer.Token, ""
	if c.IssuedAt > m.st.Seen {
		m.st.Seen = c.IssuedAt
	}
	if err := m.save(); err != nil {
		return c, fmt.Errorf("could not save the activation: %w", err)
	}
	return c, nil
}

// post sends a request to the server and returns the body of a 200 answer.
func (m *Manager) post(ctx context.Context, action, key string, extra map[string]any) ([]byte, error) {
	body := map[string]any{"key": key, "device_id": m.deviceID, "app_version": m.o.Version}
	for k, v := range extra {
		body[k] = v
	}
	if _, ok := body["nonce"]; !ok {
		body["nonce"] = randomString(24)
	}
	data, _ := json.Marshal(body)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, m.o.Server+"/api/v1/"+action, bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "skillshare-offline/"+m.o.Version)
	resp, err := m.o.HTTP.Do(req)
	if err != nil {
		return nil, fmt.Errorf("could not reach the license server: %w", err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, fmt.Errorf("could not read the license server's answer: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		se := &ServerError{Status: resp.StatusCode}
		var e struct {
			Error   string `json:"error"`
			Message string `json:"message"`
			Quota   *Quota `json:"quota"`
		}
		if json.Unmarshal(raw, &e) == nil && e.Error != "" {
			se.Code, se.Message, se.Quota = e.Error, e.Message, e.Quota
		} else {
			se.Code, se.Message = "http_error", fmt.Sprintf("the license server answered %s", resp.Status)
		}
		return nil, se
	}
	return raw, nil
}

// save writes the activation to disk. The caller holds m.mu, or is New.
func (m *Manager) save() error {
	if m.o.File == "" {
		return nil
	}
	data, err := json.MarshalIndent(m.st, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(m.o.File), 0o700); err != nil {
		return err
	}
	tmp := m.o.File + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, m.o.File)
}

// mask hides all of a key but its last group: SSO-•••••-…-KE5GA.
func mask(key string) string {
	if key == "" {
		return ""
	}
	i := strings.LastIndex(key, "-")
	if i < 0 || len(key)-i > 8 {
		return "•••••"
	}
	return "SSO-•••••-•••••-•••••-•••••" + key[i:]
}

func randomString(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return base64.RawURLEncoding.EncodeToString(b)
}
