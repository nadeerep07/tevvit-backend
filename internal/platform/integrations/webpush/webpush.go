// Package webpush sends encrypted notifications to browsers (RFC 8030, 8188, 8291 and 8292).
// The push services of Google, Apple, Mozilla and Microsoft only see encrypted bytes.
package webpush

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

var (
	// ErrGone means the browser dropped the subscription; it must be deleted.
	ErrGone = errors.New("push subscription is gone")
	// ErrInvalidSubscription means the browser's subscription data is unusable.
	ErrInvalidSubscription = errors.New("invalid push subscription")
)

const (
	recordSize = 4096
	maxPayload = 2000
	ttlSeconds = "43200" // Twelve hours: an older alert only confuses.
)

var b64 = base64.RawURLEncoding

// Subscription is what the browser hands out when staff turn alerts on.
type Subscription struct {
	Endpoint string
	P256dh   string
	Auth     string
}

// Validate checks the keys and that the endpoint belongs to a known push service. The server calls
// this URL, so anything else would let a signed-in user make the server call arbitrary addresses.
func (s Subscription) Validate() error {
	if len(s.Endpoint) > 1000 {
		return fmt.Errorf("%w: endpoint too long", ErrInvalidSubscription)
	}
	u, err := url.Parse(s.Endpoint)
	if err != nil || u.Scheme != "https" || u.User != nil || u.Port() != "" || !knownPushHost(u.Hostname()) {
		return fmt.Errorf("%w: unknown push service", ErrInvalidSubscription)
	}
	if _, _, err := s.keys(); err != nil {
		return err
	}
	return nil
}

func knownPushHost(host string) bool {
	host = strings.ToLower(host)
	switch host {
	case "fcm.googleapis.com", "updates.push.services.mozilla.com", "web.push.apple.com":
		return true
	}
	return strings.HasSuffix(host, ".push.apple.com") || strings.HasSuffix(host, ".notify.windows.com")
}

func (s Subscription) keys() (*ecdh.PublicKey, []byte, error) {
	raw, err := b64.DecodeString(strings.TrimRight(s.P256dh, "="))
	if err != nil {
		return nil, nil, fmt.Errorf("%w: p256dh", ErrInvalidSubscription)
	}
	pub, err := ecdh.P256().NewPublicKey(raw)
	if err != nil {
		return nil, nil, fmt.Errorf("%w: p256dh", ErrInvalidSubscription)
	}
	auth, err := b64.DecodeString(strings.TrimRight(s.Auth, "="))
	if err != nil || len(auth) != 16 {
		return nil, nil, fmt.Errorf("%w: auth", ErrInvalidSubscription)
	}
	return pub, auth, nil
}

// Sender signs and sends notifications for one server key.
type Sender struct {
	key       *ecdsa.PrivateKey
	publicKey string
	subject   string
	client    *http.Client
}

// NewSender reads the server's private key: 32 bytes, base64url. client may be nil.
func NewSender(privateKey, subject string, client *http.Client) (*Sender, error) {
	raw, err := b64.DecodeString(strings.TrimRight(strings.TrimSpace(privateKey), "="))
	if err != nil {
		return nil, errors.New("web push private key is not base64url")
	}
	key, err := ecdsa.ParseRawPrivateKey(elliptic.P256(), raw)
	if err != nil {
		return nil, errors.New("web push private key is not a P-256 key")
	}
	pub, err := key.PublicKey.Bytes()
	if err != nil {
		return nil, err
	}
	if client == nil {
		client = &http.Client{
			Timeout:       10 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		}
	}
	return &Sender{key: key, publicKey: b64.EncodeToString(pub), subject: subject, client: client}, nil
}

// PublicKey is the applicationServerKey browsers need to subscribe.
func (s *Sender) PublicKey() string { return s.publicKey }

// Send delivers payload to one device. ErrGone means the subscription must be deleted.
func (s *Sender) Send(ctx context.Context, sub Subscription, payload []byte) error {
	if err := sub.Validate(); err != nil {
		return err
	}
	if len(payload) > maxPayload {
		return errors.New("push payload too long")
	}
	ephemeral, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		return err
	}
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return err
	}
	body, err := encrypt(sub, payload, ephemeral, salt)
	if err != nil {
		return err
	}
	auth, err := s.authorization(sub.Endpoint, time.Now())
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, sub.Endpoint, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", auth)
	req.Header.Set("Content-Type", "application/octet-stream")
	req.Header.Set("Content-Encoding", "aes128gcm")
	req.Header.Set("TTL", ttlSeconds)
	req.Header.Set("Urgency", "high")
	resp, err := s.client.Do(req)
	if err != nil {
		// The URL is the device's secret address: never let it reach the logs.
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err
		}
		return fmt.Errorf("push service: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	switch {
	case resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusGone:
		return ErrGone
	case resp.StatusCode >= 300:
		return fmt.Errorf("push service answered %d", resp.StatusCode)
	}
	return nil
}

// encrypt implements RFC 8291 with a single aes128gcm record.
func encrypt(sub Subscription, payload []byte, ephemeral *ecdh.PrivateKey, salt []byte) ([]byte, error) {
	browserKey, authSecret, err := sub.keys()
	if err != nil {
		return nil, err
	}
	shared, err := ephemeral.ECDH(browserKey)
	if err != nil {
		return nil, err
	}
	serverPub := ephemeral.PublicKey().Bytes()
	info := "WebPush: info\x00" + string(browserKey.Bytes()) + string(serverPub)
	ikm, err := hkdf.Key(sha256.New, shared, authSecret, info, 32)
	if err != nil {
		return nil, err
	}
	cek, err := hkdf.Key(sha256.New, ikm, salt, "Content-Encoding: aes128gcm\x00", 16)
	if err != nil {
		return nil, err
	}
	nonce, err := hkdf.Key(sha256.New, ikm, salt, "Content-Encoding: nonce\x00", 12)
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(cek)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	out := append([]byte{}, salt...)
	out = binary.BigEndian.AppendUint32(out, recordSize)
	out = append(out, byte(len(serverPub)))
	out = append(out, serverPub...)
	plain := append(append([]byte{}, payload...), 2) // 2 marks the last record.
	return gcm.Seal(out, nonce, plain, nil), nil
}

// authorization builds the VAPID header (RFC 8292) that proves the message is from this server.
func (s *Sender) authorization(endpoint string, now time.Time) (string, error) {
	u, err := url.Parse(endpoint)
	if err != nil {
		return "", err
	}
	claims, err := json.Marshal(map[string]any{
		"aud": u.Scheme + "://" + u.Host, "exp": now.Add(12 * time.Hour).Unix(), "sub": s.subject,
	})
	if err != nil {
		return "", err
	}
	signed := b64.EncodeToString([]byte(`{"typ":"JWT","alg":"ES256"}`)) + "." + b64.EncodeToString(claims)
	sum := sha256.Sum256([]byte(signed))
	r, sv, err := ecdsa.Sign(rand.Reader, s.key, sum[:])
	if err != nil {
		return "", err
	}
	sig := make([]byte, 64)
	r.FillBytes(sig[:32])
	sv.FillBytes(sig[32:])
	return "vapid t=" + signed + "." + b64.EncodeToString(sig) + ", k=" + s.publicKey, nil
}
