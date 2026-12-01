package secu

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestEncryptDecryptPayload(t *testing.T) {
	for _, password := range []string{"", "secret-pass"} {
		t.Run("password="+password, func(t *testing.T) {
			priv, pub, err := GenerateRsaKeyPair(password)
			require.NoError(t, err)

			// Short payloads stay compatible with legacy "enc:" / Decrypt.
			shortPlain := `{"basic_auth":true,"basic_auth_user":"u","basic_auth_password":"p"}`
			shortCipher, err := EncryptPayload(shortPlain, pub)
			require.NoError(t, err)
			require.True(t, strings.HasPrefix(shortCipher, "enc:"))

			gotLegacy, err := Decrypt(shortCipher, priv, password)
			require.NoError(t, err)
			require.Equal(t, shortPlain, gotLegacy)

			gotShort, err := DecryptPayload(shortCipher, priv, password)
			require.NoError(t, err)
			require.Equal(t, shortPlain, gotShort)

			// Payloads exceeding RSA-2048's 245-byte single-block limit use "enc2:".
			longPlain := strings.Repeat(`{"secret":"wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY"}`, 10)
			require.Greater(t, len(longPlain), 245)

			longCipher, err := EncryptPayload(longPlain, pub)
			require.NoError(t, err)
			require.True(t, strings.HasPrefix(longCipher, hybridEncPrefix))
			require.NotContains(t, longCipher, "EXAMPLEKEY")

			gotLong, err := DecryptPayload(longCipher, priv, password)
			require.NoError(t, err)
			require.Equal(t, longPlain, gotLong)

			// Tampered envelope must fail GCM authentication.
			tampered := longCipher[:len(longCipher)-1] + "A"
			if tampered == longCipher {
				tampered = longCipher[:len(longCipher)-1] + "B"
			}
			_, err = DecryptPayload(tampered, priv, password)
			require.Error(t, err)
		})
	}
}

func TestEncryptPayloadRejectsInvalidPublicKey(t *testing.T) {
	_, err := EncryptPayload("hello", []byte("not-a-pem"))
	require.Error(t, err)
}
