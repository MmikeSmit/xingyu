package security

import (
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"io"
	"strings"

	"github.com/gin-gonic/gin"
)

const envelopeSeed = "XXX#0000$DemoSeed@0000000000000!Envelope"

type sealedPayload struct {
	V int    `json:"_v"`
	N string `json:"_n"`
	P string `json:"_p"`
}

func rc4Drop256Transform(seed, nonce string, data []byte) []byte {
	key := []byte(seed + ":" + nonce)
	if len(key) == 0 {
		return data
	}
	var s [256]byte
	for i := 0; i < 256; i++ {
		s[i] = byte(i)
	}
	var j byte
	for i := 0; i < 256; i++ {
		j = j + s[i] + key[i%len(key)]
		s[i], s[j] = s[j], s[i]
	}
	var x, y byte
	for k := 0; k < 256; k++ {
		x++
		y += s[x]
		s[x], s[y] = s[y], s[x]
	}
	out := make([]byte, len(data))
	for k := 0; k < len(data); k++ {
		x++
		y += s[x]
		s[x], s[y] = s[y], s[x]
		out[k] = data[k] ^ s[s[x]+s[y]]
	}
	return out
}

// SealJSONBytes wraps raw JSON bytes into a per-response nonce-encrypted envelope.
func SealJSONBytes(rawJSON []byte) ([]byte, error) {
	nonceBytes := make([]byte, 16)
	if _, err := rand.Read(nonceBytes); err != nil {
		return nil, err
	}
	nonceHex := hex.EncodeToString(nonceBytes)
	cipherBytes := rc4Drop256Transform(envelopeSeed, nonceHex, rawJSON)
	env := sealedPayload{
		V: 1,
		N: nonceHex,
		P: base64.StdEncoding.EncodeToString(cipherBytes),
	}
	return json.Marshal(env)
}

// TryOpenJSONBytes checks if body is a sealed envelope {_v:1, _n, _p}; if so, returns the decrypted JSON bytes and true.
func TryOpenJSONBytes(rawBody []byte) ([]byte, bool) {
	trimmed := bytes.TrimSpace(rawBody)
	if len(trimmed) < 16 || trimmed[0] != '{' || !bytes.Contains(trimmed, []byte(`"_v"`)) {
		return rawBody, false
	}
	var env sealedPayload
	if err := json.Unmarshal(trimmed, &env); err != nil || env.V != 1 || len(env.N) < 8 || env.P == "" {
		return rawBody, false
	}
	cipherBytes, err := base64.StdEncoding.DecodeString(env.P)
	if err != nil {
		return rawBody, false
	}
	plain := rc4Drop256Transform(envelopeSeed, env.N, cipherBytes)
	return plain, true
}

type envelopeResponseWriter struct {
	gin.ResponseWriter
	buf       bytes.Buffer
	capturing bool
}

func (w *envelopeResponseWriter) Write(b []byte) (int, error) {
	if w.capturing {
		return w.buf.Write(b)
	}
	return w.ResponseWriter.Write(b)
}

func (w *envelopeResponseWriter) WriteString(s string) (int, error) {
	if w.capturing {
		return w.buf.WriteString(s)
	}
	return w.ResponseWriter.WriteString(s)
}

// PayloadEnvelopeMiddleware transparently decrypts incoming sealed JSON requests and seals outgoing JSON responses
// in production (or whenever X-Xl-Envelope: 1 is present), defeating curl scraping and F12 plaintext inspection.
func PayloadEnvelopeMiddleware(enforceInProd bool) gin.HandlerFunc {
	return func(c *gin.Context) {
		path := c.Request.URL.Path
		if strings.HasPrefix(path, "/api/v1/webhooks/") || strings.HasPrefix(path, "/api/v1/partner/") {
			c.Next()
			return
		}

		clientRequested := c.GetHeader("X-Xl-Envelope") == "1"
		shouldSealResp := enforceInProd || clientRequested

		if c.Request.Body != nil && c.Request.ContentLength != 0 {
			rawReq, err := io.ReadAll(c.Request.Body)
			if err == nil && len(bytes.TrimSpace(rawReq)) > 0 {
				if opened, wasSealed := TryOpenJSONBytes(rawReq); wasSealed {
					c.Request.Body = io.NopCloser(bytes.NewReader(opened))
					c.Request.ContentLength = int64(len(opened))
				} else if enforceInProd {
					rawErr, _ := json.Marshal(map[string]string{
						"error_code": "ENVELOPE_REQUIRED",
						"message":    "非法请求报文",
					})
					if sealedErr, sErr := SealJSONBytes(rawErr); sErr == nil {
						c.Data(400, "application/json; charset=utf-8", sealedErr)
					} else {
						c.Data(400, "application/json; charset=utf-8", rawErr)
					}
					c.Abort()
					return
				} else {
					c.Request.Body = io.NopCloser(bytes.NewReader(rawReq))
				}
			}
		}

		if !shouldSealResp {
			c.Next()
			return
		}

		ew := &envelopeResponseWriter{
			ResponseWriter: c.Writer,
			capturing:      true,
		}
		c.Writer = ew
		c.Next()

		rawResp := ew.buf.Bytes()
		ct := ew.Header().Get("Content-Type")
		if len(rawResp) > 0 && strings.Contains(strings.ToLower(ct), "application/json") {
			if sealed, err := SealJSONBytes(rawResp); err == nil {
				ew.Header().Del("Content-Length")
				_, _ = ew.ResponseWriter.Write(sealed)
				return
			}
		}
		_, _ = ew.ResponseWriter.Write(rawResp)
	}
}
