package models

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/ccfos/nightingale/v6/pkg/ctx"
	"github.com/ccfos/nightingale/v6/pkg/secu"
)

const PasswordPolicyConfigKey = "password_policy"

const (
	minPasswordLength = 8
	maxPasswordLength = 64
	blocklistHashSize = 16
)

type PasswordPolicy struct {
	MinLength     int      `json:"min_length"`
	MaxLength     int      `json:"max_length"`
	MinTypes      int      `json:"min_types"`
	RequiredTypes []string `json:"required_types"`
}

var passwordTypes = [...]string{"uppercase", "lowercase", "digit", "special"}

var ErrStoredPasswordPolicy = errors.New("The saved password policy is invalid")

// See password_blocklist.LICENSE for source and file format.
//
//go:embed password_blocklist.bin
var passwordBlocklist []byte

func GetPasswordPolicy(ctx *ctx.Context) (PasswordPolicy, error) {
	raw, err := ConfigsGet(ctx, PasswordPolicyConfigKey)
	if err != nil {
		return PasswordPolicy{}, err
	}
	if raw == "" {
		return defaultPasswordPolicy(), nil
	}
	policy, err := parsePasswordPolicy(raw)
	if err != nil {
		return defaultPasswordPolicy(), ErrStoredPasswordPolicy
	}
	return policy, nil
}

func defaultPasswordPolicy() PasswordPolicy {
	return PasswordPolicy{MinLength: minPasswordLength, MaxLength: 20, MinTypes: 2, RequiredTypes: []string{}}
}

func parsePasswordPolicy(raw string) (PasswordPolicy, error) {
	policy := PasswordPolicy{MinTypes: -1}
	decoder := json.NewDecoder(strings.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&policy); err != nil || decoder.Decode(new(json.RawMessage)) != io.EOF {
		return PasswordPolicy{}, errors.New("Invalid password policy")
	}
	if policy.MinLength < minPasswordLength || policy.MaxLength < policy.MinLength || policy.MaxLength > maxPasswordLength {
		return PasswordPolicy{}, errors.New("Password policy length range must be between 8 and 64")
	}
	if policy.MinTypes < 0 || policy.MinTypes > len(passwordTypes) {
		return PasswordPolicy{}, errors.New("Password policy character type count must be between 0 and 4")
	}

	seen := make(map[string]bool, len(passwordTypes))
	for _, kind := range policy.RequiredTypes {
		if !slices.Contains(passwordTypes[:], kind) || seen[kind] {
			return PasswordPolicy{}, errors.New("Invalid required password character types")
		}
		seen[kind] = true
	}
	if policy.RequiredTypes == nil {
		policy.RequiredTypes = []string{}
	}
	return policy, nil
}

func validatedPolicySlot(key, value string, external int) (*int, error) {
	if key != PasswordPolicyConfigKey || external != 0 {
		return nil, nil
	}
	if _, err := parsePasswordPolicy(value); err != nil {
		return nil, err
	}
	slot := localAuthID
	return &slot, nil
}

func (p PasswordPolicy) validate(username, password string) error {
	if length := utf8.RuneCountInString(password); length < p.MinLength || length > p.MaxLength {
		return fmt.Errorf("Password must contain between %d and %d characters", p.MinLength, p.MaxLength)
	}
	if !utf8.ValidString(password) {
		return errors.New("Password must be valid UTF-8")
	}

	trimmed := strings.TrimSpace(password)
	if strings.EqualFold(trimmed, strings.TrimSpace(username)) || blockedPassword(password) || (trimmed != password && blockedPassword(trimmed)) {
		return errors.New("Choose a password that is not common, compromised, or associated with this account or product")
	}

	var seen [len(passwordTypes)]bool
	for _, char := range password {
		switch {
		case unicode.IsUpper(char):
			seen[0] = true
		case unicode.IsLower(char):
			seen[1] = true
		case unicode.IsDigit(char):
			seen[2] = true
		case unicode.IsPunct(char) || unicode.IsSymbol(char):
			seen[3] = true
		}
	}
	for _, kind := range p.RequiredTypes {
		if !seen[slices.Index(passwordTypes[:], kind)] {
			return fmt.Errorf("Password must contain the required character type: %s", kind)
		}
	}
	count := 0
	for _, found := range seen {
		if found {
			count++
		}
	}
	if count < p.MinTypes {
		return fmt.Errorf("Password must contain at least %d of uppercase letters, lowercase letters, digits, and special characters", p.MinTypes)
	}
	return nil
}

func blockedPassword(password string) bool {
	folded := strings.ToLower(password)
	switch folded {
	case "nightingale", "flashcat", "夜莺", "n9e", "root.2020", "password123!", "admin123!", "qwerty123!":
		return true
	}
	digest := sha256.Sum256([]byte(folded))
	count := len(passwordBlocklist) / blocklistHashSize
	index := sort.Search(count, func(i int) bool {
		entry := passwordBlocklist[i*blocklistHashSize : (i+1)*blocklistHashSize]
		return bytes.Compare(entry, digest[:blocklistHashSize]) >= 0
	})
	return index < count && bytes.Equal(passwordBlocklist[index*blocklistHashSize:(index+1)*blocklistHashSize], digest[:blocklistHashSize])
}

// SaveLocalPassword keeps validation and persistence in the same transaction
// as the policy snapshot. save must perform database writes through tx.
func SaveLocalPassword(origin *ctx.Context, username, password string, save func(tx *ctx.Context, digest string) error) error {
	clear, ok := secu.NormalizeLegacyPassword(password)
	if !ok {
		return errors.New("Password must be valid UTF-8")
	}
	return localAuthTransaction(origin, func(tx *ctx.Context) error {
		policy, err := GetPasswordPolicy(tx)
		if err != nil {
			return err
		}
		if err := policy.validate(username, clear); err != nil {
			return err
		}
		digest, err := CryptoPass(tx, clear)
		if err != nil {
			return err
		}
		return save(tx, digest)
	})
}

// SaveGeneratedLocalPassword provisions a managed account without persisting
// its cleartext password. Generate and save under the current policy lock.
func SaveGeneratedLocalPassword(origin *ctx.Context, username string, save func(tx *ctx.Context, digest string) error) (string, error) {
	const alphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789!@"
	var password string
	err := localAuthTransaction(origin, func(tx *ctx.Context) error {
		policy, err := GetPasswordPolicy(tx)
		if err != nil {
			return err
		}
		policy.MinTypes = len(passwordTypes)
		random := make([]byte, policy.MaxLength)
		for attempt := 0; attempt < 128; attempt++ {
			if _, err := rand.Read(random); err != nil {
				return err
			}
			for i, value := range random {
				random[i] = alphabet[value&63]
			}
			password = string(random)
			if policy.validate(username, password) == nil {
				digest, err := CryptoPass(tx, password)
				if err != nil {
					return err
				}
				return save(tx, digest)
			}
		}
		return errors.New("Could not generate a compliant password")
	})
	if err != nil {
		return "", err
	}
	return password, nil
}
