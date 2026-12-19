package webpush

import (
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/sha256"
	"errors"
	"math/big"
	"strings"
	"testing"
	"time"
)

// Example from RFC 8291, section 5 and appendix A.
func TestEncrypt_RFC8291Example(t *testing.T) {
	sub := Subscription{
		Endpoint: "https://fcm.googleapis.com/fcm/send/x",
		P256dh:   "BCVxsr7N_eNgVRqvHtD0zTZsEc6-VV-JvLexhqUzORcxaOzi6-AYWXvTBHm4bjyPjs7Vd8pZGH6SRpkNtoIAiw4",
		Auth:     "BTBZMqHH6r4Tts7J_aSIgg",
	}
	raw, _ := b64.DecodeString("yfWPiYE-n46HLnH0KqZOF1fJJU3MYrct3AELtAQ-oRw")
	key, err := ecdh.P256().NewPrivateKey(raw)
	if err != nil {
		t.Fatal(err)
	}
	salt, _ := b64.DecodeString("DGv6ra1nlYgDCS1FRnbzlw")
	got, err := encrypt(sub, []byte("When I grow up, I want to be a watermelon"), key, salt)
	if err != nil {
		t.Fatal(err)
	}
	want := "DGv6ra1nlYgDCS1FRnbzlwAAEABBBP4z9KsN6nGRTbVYI_c7VJSPQTBtkgcy27mlmlMoZIIgDll6e3vCYLocInmYWAmS6TlzAC8wEqKK6PBru3jl7A_yl95bQpu6cVPTpK4Mqgkf1CXztLVBSt2Ks3oZwbuwXPXLWyouBWLVWGNWQexSgSxsj_Qulcy4a-fN"
	if b64.EncodeToString(got) != want {
		t.Fatalf("got %s", b64.EncodeToString(got))
	}
	if err := sub.Validate(); err != nil {
		t.Fatal(err)
	}
}

func TestValidate_OnlyKnownPushServices(t *testing.T) {
	ok := Subscription{P256dh: "BCVxsr7N_eNgVRqvHtD0zTZsEc6-VV-JvLexhqUzORcxaOzi6-AYWXvTBHm4bjyPjs7Vd8pZGH6SRpkNtoIAiw4", Auth: "BTBZMqHH6r4Tts7J_aSIgg"}
	for endpoint, allowed := range map[string]bool{
		"https://fcm.googleapis.com/fcm/send/a":              true,
		"https://web.push.apple.com/QGx":                     true,
		"https://updates.push.services.mozilla.com/wpush/v2": true,
		"https://wns2-par02p.notify.windows.com/w/?token=x":  true,
		"http://fcm.googleapis.com/a":                        false,
		"https://fcm.googleapis.com:8443/a":                  false,
		"https://169.254.169.254/latest/meta-data":           false,
		"https://localhost/a":                                false,
		"https://evilpush.apple.com.example.org/a":           false,
		"https://notify.windows.com.evil.org/":               false,
		"https://user@fcm.googleapis.com/a":                  false,
		"":                                                   false,
	} {
		s := ok
		s.Endpoint = endpoint
		if err := s.Validate(); (err == nil) != allowed || (err != nil && !errors.Is(err, ErrInvalidSubscription)) {
			t.Errorf("%s: %v", endpoint, err)
		}
	}
	bad := ok
	bad.Endpoint, bad.Auth = "https://fcm.googleapis.com/a", "short"
	if bad.Validate() == nil {
		t.Error("a wrong auth secret must be refused")
	}
}

func TestAuthorization_SignedForThePushService(t *testing.T) {
	s, err := NewSender("yfWPiYE-n46HLnH0KqZOF1fJJU3MYrct3AELtAQ-oRw", "https://tevvit.com", nil)
	if err != nil {
		t.Fatal(err)
	}
	h, err := s.authorization("https://web.push.apple.com/secret-device", time.Unix(1_800_000_000, 0))
	if err != nil {
		t.Fatal(err)
	}
	token, key, _ := strings.Cut(strings.TrimPrefix(h, "vapid t="), ", k=")
	parts := strings.Split(token, ".")
	claims, _ := b64.DecodeString(parts[1])
	if key != s.PublicKey() || string(claims) != `{"aud":"https://web.push.apple.com","exp":1800043200,"sub":"https://tevvit.com"}` {
		t.Fatalf("header = %s claims = %s", h, claims)
	}
	pubRaw, _ := b64.DecodeString(key)
	pub, err := ecdsa.ParseUncompressedPublicKey(elliptic.P256(), pubRaw)
	if err != nil {
		t.Fatal(err)
	}
	sig, _ := b64.DecodeString(parts[2])
	sum := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if len(sig) != 64 || !ecdsa.Verify(pub, sum[:], new(big.Int).SetBytes(sig[:32]), new(big.Int).SetBytes(sig[32:])) {
		t.Fatal("signature does not verify")
	}
	for _, bad := range []string{"", "x", "!!!!", "AAAA"} {
		if _, err := NewSender(bad, "", nil); err == nil {
			t.Errorf("key %q must be refused", bad)
		}
	}
}
