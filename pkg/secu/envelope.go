package secu

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"fmt"
	"io"
	"strings"
)

const hybridEncPrefix = "enc2:"

// EncryptPayload encrypts arbitrarily sized plaintext with an RSA public key.
// Payloads that fit in a single PKCS#1 v1.5 block keep the legacy "enc:" format
// so older edge nodes can decrypt them during rolling upgrades; larger payloads
// (e.g. cloud auth configs) use hybrid RSA + AES-256-GCM with the "enc2:" prefix.
func EncryptPayload(value string, publicKeyData []byte) (string, error) {
	publicKey, err := parseRSAPublicKey(publicKeyData)
	if err != nil {
		return "", err
	}

	raw := []byte(value)
	if len(raw) <= publicKey.Size()-11 {
		ciphertext, err := rsa.EncryptPKCS1v15(rand.Reader, publicKey, raw)
		if err != nil {
			return "", fmt.Errorf("failed to encrypt value: %w", err)
		}
		return "enc:" + BASE64StdEncode(ciphertext), nil
	}

	aesKey := make([]byte, 32)
	if _, err := io.ReadFull(rand.Reader, aesKey); err != nil {
		return "", fmt.Errorf("failed to generate envelope key: %w", err)
	}
	block, err := aes.NewCipher(aesKey)
	if err != nil {
		return "", fmt.Errorf("failed to create aes cipher: %w", err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", fmt.Errorf("failed to create gcm cipher: %w", err)
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return "", fmt.Errorf("failed to generate nonce: %w", err)
	}
	sealed := gcm.Seal(nonce, nonce, raw, nil)

	encKey, err := rsa.EncryptPKCS1v15(rand.Reader, publicKey, aesKey)
	if err != nil {
		return "", fmt.Errorf("failed to encrypt envelope key: %w", err)
	}
	return hybridEncPrefix + BASE64StdEncode(encKey) + "." + BASE64StdEncode(sealed), nil
}

// DecryptPayload decrypts both legacy "enc:" single-block RSA values and
// hybrid "enc2:" envelopes produced by EncryptPayload.
func DecryptPayload(cipherText string, privateKeyByte []byte, password string) (string, error) {
	if !strings.HasPrefix(cipherText, hybridEncPrefix) {
		return Decrypt(cipherText, privateKeyByte, password)
	}

	body := strings.TrimPrefix(cipherText, hybridEncPrefix)
	parts := strings.SplitN(body, ".", 2)
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return "", fmt.Errorf("invalid hybrid ciphertext format")
	}

	encKey, err := base64.StdEncoding.DecodeString(parts[0])
	if err != nil {
		return "", fmt.Errorf("failed to decode envelope key: %w", err)
	}
	sealed, err := base64.StdEncoding.DecodeString(parts[1])
	if err != nil {
		return "", fmt.Errorf("failed to decode envelope payload: %w", err)
	}

	privateKey, err := parseRSAPrivateKey(privateKeyByte, password)
	if err != nil {
		return "", err
	}
	aesKey, err := rsa.DecryptPKCS1v15(rand.Reader, privateKey, encKey)
	if err != nil {
		return "", fmt.Errorf("failed to decrypt envelope key: %w", err)
	}

	block, err := aes.NewCipher(aesKey)
	if err != nil {
		return "", fmt.Errorf("failed to create aes cipher: %w", err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", fmt.Errorf("failed to create gcm cipher: %w", err)
	}
	if len(sealed) < gcm.NonceSize() {
		return "", fmt.Errorf("invalid envelope payload: too short")
	}
	plain, err := gcm.Open(nil, sealed[:gcm.NonceSize()], sealed[gcm.NonceSize():], nil)
	if err != nil {
		return "", fmt.Errorf("failed to decrypt envelope payload: %w", err)
	}
	return string(plain), nil
}

func parseRSAPublicKey(publicKeyData []byte) (*rsa.PublicKey, error) {
	block, _ := pem.Decode(publicKeyData)
	if block == nil {
		return nil, fmt.Errorf("failed to decode public key: not PEM")
	}
	parsed, err := x509.ParsePKIXPublicKey(block.Bytes)
	if err != nil {
		return nil, fmt.Errorf("failed to parse public key: %w", err)
	}
	pub, ok := parsed.(*rsa.PublicKey)
	if !ok {
		return nil, fmt.Errorf("failed to assert parsed key as RSA public key")
	}
	return pub, nil
}

func parseRSAPrivateKey(privateKeyByte []byte, password string) (*rsa.PrivateKey, error) {
	block, _ := pem.Decode(privateKeyByte)
	if block == nil {
		return nil, fmt.Errorf("private key block is nil")
	}
	decrypted, err := x509.DecryptPEMBlock(block, []byte(password))
	if err == nil {
		return x509.ParsePKCS1PrivateKey(decrypted)
	}
	if password == "" {
		return x509.ParsePKCS1PrivateKey(block.Bytes)
	}
	return nil, err
}
