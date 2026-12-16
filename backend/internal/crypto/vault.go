package crypto

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"strings"
)

const cdkAlphabet = "23456789ABCDEFGHJKLMNPQRSTUVWXYZ" // Unambiguous uppercase alphanumeric (no 0/O/1/I)

// EphemeralVault provides AES-256-GCM authenticated encryption for transient session/cookie credentials.
// Raw customer sessions/cookies are NEVER written to persistent SQL tables or application logs.
type EphemeralVault struct {
	aead cipher.AEAD
}

func NewEphemeralVault(hexKey string) (*EphemeralVault, error) {
	key, err := hex.DecodeString(hexKey)
	if err != nil || len(key) != 32 {
		return nil, errors.New("vault AES key must be 32 bytes (64 hex chars)")
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	return &EphemeralVault{aead: aead}, nil
}

// Seal encrypts plaintext credential bound to contextAAD (e.g. redemption_token) so ciphertexts cannot be swapped across orders.
func (v *EphemeralVault) Seal(plaintext string, contextAAD string) (string, error) {
	nonce := make([]byte, v.aead.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return "", err
	}
	ct := v.aead.Seal(nonce, nonce, []byte(plaintext), []byte(contextAAD))
	return base64.RawURLEncoding.EncodeToString(ct), nil
}

// Open decrypts ciphertext using the exact matching contextAAD.
func (v *EphemeralVault) Open(encoded string, contextAAD string) (string, error) {
	raw, err := base64.RawURLEncoding.DecodeString(encoded)
	if err != nil {
		return "", err
	}
	ns := v.aead.NonceSize()
	if len(raw) < ns {
		return "", errors.New("ciphertext too short")
	}
	nonce, ct := raw[:ns], raw[ns:]
	pt, err := v.aead.Open(nil, nonce, ct, []byte(contextAAD))
	if err != nil {
		return "", err
	}
	return string(pt), nil
}

// GenerateCDK creates a high-entropy CSPRNG code in format SE-XXXX-XXXX-XXXX-XXXX
// where the last 2 characters are an HMAC-SHA256 checksum to reject brute-force typos/enumeration before DB hit.
func GenerateCDK(hmacSecret string) (string, error) {
	buf := make([]byte, 14)
	if _, err := io.ReadFull(rand.Reader, buf); err != nil {
		return "", err
	}
	chars := make([]byte, 16)
	for i := 0; i < 14; i++ {
		chars[i] = cdkAlphabet[int(buf[i])%len(cdkAlphabet)]
	}
	mac := hmac.New(sha256.New, []byte(hmacSecret))
	mac.Write(chars[:14])
	sum := mac.Sum(nil)
	chars[14] = cdkAlphabet[int(sum[0])%len(cdkAlphabet)]
	chars[15] = cdkAlphabet[int(sum[1])%len(cdkAlphabet)]

	return fmt.Sprintf("SE-%s-%s-%s-%s",
		string(chars[0:4]),
		string(chars[4:8]),
		string(chars[8:12]),
		string(chars[12:16]),
	), nil
}

// VerifyCDKFormatAndChecksum validates format SE-XXXX-XXXX-XXXX-XXXX and cryptographic checksum in O(1) without touching DB.
func VerifyCDKFormatAndChecksum(code string, hmacSecret string) bool {
	normalized := NormalizeCDK(code)
	if !strings.HasPrefix(normalized, "SE-") || len(normalized) != 22 {
		return false
	}
	parts := strings.Split(normalized, "-")
	if len(parts) != 5 || parts[0] != "SE" {
		return false
	}
	raw := parts[1] + parts[2] + parts[3] + parts[4]
	if len(raw) != 16 {
		return false
	}
	for i := 0; i < 16; i++ {
		if !strings.ContainsRune(cdkAlphabet, rune(raw[i])) {
			return false
		}
	}
	mac := hmac.New(sha256.New, []byte(hmacSecret))
	mac.Write([]byte(raw[:14]))
	sum := mac.Sum(nil)
	c14 := cdkAlphabet[int(sum[0])%len(cdkAlphabet)]
	c15 := cdkAlphabet[int(sum[1])%len(cdkAlphabet)]
	return raw[14] == c14 && raw[15] == c15
}

func NormalizeCDK(code string) string {
	return strings.ToUpper(strings.TrimSpace(code))
}

// MaskEmail desensitizes customer emails or phone identities (e.g. "alice.smith@gmail.com" -> "al***h@gmail.com",
// "+34603575341 (Tristan)" -> "+346****341") so public third-party lookup APIs never leak raw customer PII.
func MaskEmail(email string) string {
	email = strings.TrimSpace(email)
	if email == "" {
		return ""
	}
	at := strings.IndexByte(email, '@')
	if at <= 0 {
		// Strip trailing " (Nickname)" on phone-only identities when masking for public lookups
		base := email
		if idx := strings.Index(base, " ("); idx > 0 {
			base = strings.TrimSpace(base[:idx])
		}
		runes := []rune(base)
		n := len(runes)
		switch {
		case n <= 2:
			return "***"
		case n <= 6:
			return string(runes[:1]) + "***" + string(runes[n-1:])
		default:
			return string(runes[:4]) + "****" + string(runes[n-3:])
		}
	}
	local, domain := email[:at], email[at:]
	switch {
	case len(local) <= 1:
		return local + "***" + domain
	case len(local) <= 3:
		return local[:1] + "***" + domain
	default:
		return local[:2] + "***" + local[len(local)-1:] + domain
	}
}

// HashEmail creates a salted SHA-256 hash so admins can still correlate repeat orders for the same account without storing raw PII if desired.
func HashIdentifier(value, salt string) string {
	mac := hmac.New(sha256.New, []byte(salt))
	mac.Write([]byte(strings.ToLower(strings.TrimSpace(value))))
	return hex.EncodeToString(mac.Sum(nil))[:24]
}

// RandomToken generates a URL-safe random token.
func RandomToken(prefix string, byteLen int) string {
	b := make([]byte, byteLen)
	_, _ = rand.Read(b)
	return prefix + base64.RawURLEncoding.EncodeToString(b)
}

// ComputeHMACSHA256 computes hex-encoded HMAC-SHA256 for Partner / Dujiao-Next API request verification.
func ComputeHMACSHA256(secret, payload string) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(payload))
	return hex.EncodeToString(mac.Sum(nil))
}
