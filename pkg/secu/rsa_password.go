package secu

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"strings"
	"unicode/utf8"
)

const passwordEnvelope = "rsa-oaep-aes-gcm-v3:"
const PasswordEnvelopeVersion = 3

var errPasswordDecrypt = errors.New("Password decryption error")

func PasswordEnvelopeChallenge(value string) (string, bool) {
	envelope, wrapped := strings.CutPrefix(value, passwordEnvelope)
	if !wrapped {
		return "", false
	}
	challenge, _, _ := strings.Cut(envelope, "~")
	return challenge, true
}

type PasswordEnvelopeKey struct {
	privateKey   *rsa.PrivateKey
	publicKey    string
	challengeKey [sha256.Size]byte
}

func ParsePasswordEnvelopeKey(privatePEM []byte) (*PasswordEnvelopeKey, error) {
	key, err := parseRSAPrivateKey(privatePEM, "")
	if err != nil {
		return nil, err
	}
	public, err := x509.MarshalPKIXPublicKey(&key.PublicKey)
	if err != nil {
		return nil, err
	}
	return &PasswordEnvelopeKey{
		privateKey:   key,
		publicKey:    base64.StdEncoding.EncodeToString(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: public})),
		challengeKey: sha256.Sum256(append([]byte("n9e-password-challenge:"), x509.MarshalPKCS1PrivateKey(key)...)),
	}, nil
}

func (key *PasswordEnvelopeKey) PublicKey() string {
	return key.publicKey
}

func (key *PasswordEnvelopeKey) ChallengeKey() []byte {
	return key.challengeKey[:]
}

func ValidLegacyPasswordSubmission(value string, publicPEM []byte) bool {
	block, _ := pem.Decode(publicPEM)
	if block == nil {
		return false
	}
	var parsed any
	var err error
	if block.Type == "RSA PUBLIC KEY" {
		parsed, err = x509.ParsePKCS1PublicKey(block.Bytes)
	} else {
		parsed, err = x509.ParsePKIXPublicKey(block.Bytes)
	}
	if err != nil {
		return false
	}
	key, ok := parsed.(*rsa.PublicKey)
	if !ok {
		return false
	}
	data, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(value, "enc:"))
	return err == nil && len(data) == key.Size()
}

func (key *PasswordEnvelopeKey) ValidSubmission(value string) bool {
	_, _, _, err := key.parseSubmission(value)
	return err == nil
}

func (key *PasswordEnvelopeKey) parseSubmission(value string) (string, []byte, []byte, error) {
	envelope, wrapped := strings.CutPrefix(value, passwordEnvelope)
	challenge, payload, separated := strings.Cut(envelope, "~")
	wrappedKey, encrypted, ok := strings.Cut(payload, ".")
	if !wrapped || !separated || challenge == "" || !ok || len(envelope) > 8192 || key == nil {
		return "", nil, nil, errPasswordDecrypt
	}
	rsaCipher, err := base64.StdEncoding.DecodeString(wrappedKey)
	if err != nil || len(rsaCipher) != key.privateKey.Size() {
		return "", nil, nil, errPasswordDecrypt
	}
	data, err := base64.StdEncoding.DecodeString(encrypted)
	if err != nil || len(data) < 12+16 { // AES-GCM nonce and authentication tag.
		return "", nil, nil, errPasswordDecrypt
	}
	return challenge, rsaCipher, data, nil
}

func DecryptPassword(value string, privateKeyPEM []byte, passphrase string, envelopeKey *PasswordEnvelopeKey) (string, error) {
	if !strings.HasPrefix(value, passwordEnvelope) {
		if strings.HasPrefix(value, "rsa-aes-gcm:") || strings.HasPrefix(value, "rsa-oaep-aes-gcm:") {
			return "", errPasswordDecrypt
		}
		return Decrypt(value, privateKeyPEM, passphrase)
	}

	challenge, key, data, err := envelopeKey.parseSubmission(value)
	if err != nil {
		return "", errPasswordDecrypt
	}
	sessionKey, err := rsa.DecryptOAEP(sha256.New(), rand.Reader, envelopeKey.privateKey, key, nil)
	if err != nil || len(sessionKey) != 32 {
		return "", errPasswordDecrypt
	}
	block, _ := aes.NewCipher(sessionKey)
	aead, err := cipher.NewGCM(block)
	if err != nil || len(data) < aead.NonceSize()+aead.Overhead() {
		return "", errPasswordDecrypt
	}
	nonce, ciphertext := data[:aead.NonceSize()], data[aead.NonceSize():]
	clear, err := aead.Open(nil, nonce, ciphertext, []byte(passwordEnvelope+challenge))
	if err != nil || !utf8.Valid(clear) {
		return "", errPasswordDecrypt
	}
	return string(clear), nil
}

// NormalizeLegacyPassword accepts valid UTF-8 or the exact encoding older
// JSEncrypt produces. Every surrogate must occur in a complete high/low pair.
func NormalizeLegacyPassword(raw string) (string, bool) {
	if utf8.ValidString(raw) {
		return raw, true
	}

	var clear strings.Builder
	for len(raw) > 0 {
		r, size := utf8.DecodeRuneInString(raw)
		if r != utf8.RuneError || size != 1 {
			if size == 4 {
				return "", false // Legacy JSEncrypt uses pairs for all supplementary characters.
			}
			clear.WriteString(raw[:size])
			raw = raw[size:]
			continue
		}
		if len(raw) < 6 || raw[0] != 0xed || raw[1] < 0xa0 || raw[1] > 0xaf || raw[2]&0xc0 != 0x80 ||
			raw[3] != 0xed || raw[4] < 0xb0 || raw[4] > 0xbf || raw[5]&0xc0 != 0x80 {
			return "", false
		}
		high := rune(raw[1]&0x0f)<<6 | rune(raw[2]&0x3f)
		low := rune(raw[4]&0x0f)<<6 | rune(raw[5]&0x3f)
		clear.WriteRune(0x10000 + (high << 10) + low)
		raw = raw[6:]
	}
	return clear.String(), true
}
