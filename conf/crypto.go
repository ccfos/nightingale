package conf

import (
	"fmt"

	"github.com/ccfos/nightingale/v6/pkg/secu"
)

func decryptConfig(config *ConfigType, cryptoKey string) error {
	decryptDsn, err := secu.DealWithDecrypt(config.DB.DSN, cryptoKey)
	if err != nil {
		return fmt.Errorf("failed to decrypt the db dsn: %s", err)
	}

	config.DB.DSN = decryptDsn

	decryptRedisPwd, err := secu.DealWithDecrypt(config.Redis.Password, cryptoKey)
	if err != nil {
		return fmt.Errorf("failed to decrypt the redis password: %s", err)
	}

	config.Redis.Password = decryptRedisPwd

	for k := range config.HTTP.APIForService.BasicAuth {
		decryptPwd, err := secu.DealWithDecrypt(config.HTTP.APIForService.BasicAuth[k], cryptoKey)
		if err != nil {
			return fmt.Errorf("failed to decrypt http basic auth password: %s", err)
		}

		config.HTTP.APIForService.BasicAuth[k] = decryptPwd
	}

	for k := range config.HTTP.APIForAgent.BasicAuth {
		decryptPwd, err := secu.DealWithDecrypt(config.HTTP.APIForAgent.BasicAuth[k], cryptoKey)
		if err != nil {
			return fmt.Errorf("failed to decrypt http basic auth password: %s", err)
		}

		config.HTTP.APIForAgent.BasicAuth[k] = decryptPwd
	}

	if config.HTTP.ExposeMetrics {
		for username, password := range config.HTTP.MetricsBasicAuth {
			decrypted, err := secu.DealWithDecrypt(password, cryptoKey)
			if err != nil {
				return fmt.Errorf("failed to decrypt HTTP.MetricsBasicAuth password: %w", err)
			}
			config.HTTP.MetricsBasicAuth[username] = decrypted
		}
	}

	for i, v := range config.Pushgw.Writers {
		decryptWriterPwd, err := secu.DealWithDecrypt(v.BasicAuthPass, cryptoKey)
		if err != nil {
			return fmt.Errorf("failed to decrypt writer basic auth password: %s", err)
		}

		config.Pushgw.Writers[i].BasicAuthPass = decryptWriterPwd
	}

	decryptTsdbPwd, err := secu.DealWithDecrypt(config.EmbeddedTSDB.BasicAuthPass, cryptoKey)
	if err != nil {
		return fmt.Errorf("failed to decrypt embedded tsdb basic auth password: %s", err)
	}

	config.EmbeddedTSDB.BasicAuthPass = decryptTsdbPwd

	return nil
}
