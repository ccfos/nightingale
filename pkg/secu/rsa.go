package secu

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"fmt"

	"github.com/toolkits/pkg/logger"
)

func Decrypt(cipherText string, privateKeyByte []byte, password string) (decrypted string, err error) {
	// 移除 "enc:" 前缀（如果存在）
	if len(cipherText) > 4 && cipherText[:4] == "enc:" {
		cipherText = cipherText[4:]
	}

	decodeCipher, _ := base64.StdEncoding.DecodeString(cipherText)
	privateKey, err := parseRSAPrivateKey(privateKeyByte, password)
	if err != nil {
		logger.Error("Failed to parse private key:", err)
		return "", err
	}
	decryptedByte, err := rsa.DecryptPKCS1v15(rand.Reader, privateKey, decodeCipher)
	if err != nil {
		logger.Error("Failed to decrypt data:", err)
		return "", err
	}
	return string(decryptedByte), nil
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

func EncryptValue(value string, publicKeyData []byte) (string, error) {
	publicKeyBlock, _ := pem.Decode(publicKeyData)
	if publicKeyBlock == nil {
		return "", fmt.Errorf("failed to decode public key: not PEM")
	}
	parsedPublicKey, err := x509.ParsePKIXPublicKey(publicKeyBlock.Bytes)
	if err != nil {
		return "", fmt.Errorf("failed to parse public key: %v", err)
	}
	publicKey, ok := parsedPublicKey.(*rsa.PublicKey)
	if !ok {
		return "", fmt.Errorf("failed to assert parsed key as RSA public key")
	}

	ciphertext, err := rsa.EncryptPKCS1v15(rand.Reader, publicKey, []byte(value))
	if err != nil {
		return "", fmt.Errorf("failed to encrypt value: %v", err)
	}
	// 添加 "enc:" 前缀标记这是加密数据
	return "enc:" + BASE64StdEncode(ciphertext), nil
}

func GenerateRsaKeyPair(password string) (privateByte, publicByte []byte, err error) {
	privateKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		err = fmt.Errorf("failed to GenerateKey: %v", err)
		return
	}
	block := &pem.Block{
		Type:  "RSA PRIVATE KEY",
		Bytes: x509.MarshalPKCS1PrivateKey(privateKey),
	}

	var encryptedBlock *pem.Block
	if password != "" {
		encryptedBlock, err = x509.EncryptPEMBlock(rand.Reader, block.Type, block.Bytes, []byte(password), x509.PEMCipherAES256)
		if err != nil {
			err = fmt.Errorf("failed to EncryptPEMBlock: %v", err)
			return
		}
	} else {
		encryptedBlock = block
	}
	privateByte = pem.EncodeToMemory(encryptedBlock)

	publicKey := &privateKey.PublicKey
	publicKeyBytes, err := x509.MarshalPKIXPublicKey(publicKey)
	if err != nil {
		err = fmt.Errorf("failed to MarshalPKIXPublicKey: %v", err)
		return
	}
	block = &pem.Block{
		Type:  "PUBLIC KEY",
		Bytes: publicKeyBytes,
	}
	publicByte = pem.EncodeToMemory(block)

	return
}
