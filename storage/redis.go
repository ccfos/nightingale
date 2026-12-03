package storage

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/ccfos/nightingale/v6/pkg/tlsx"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
	"github.com/toolkits/pkg/logger"
)

type RedisConfig struct {
	Address  string
	Username string
	Password string
	DB       int
	tlsx.ClientConfig
	RedisType         string
	MasterName        string
	SentinelUsername  string
	SentinelPassword  string
	DialTimeoutMills  int // default 5000 ms
	ReadTimeoutMills  int // default 3000 ms
	WriteTimeoutMills int // default 3000 ms
}

type Redis redis.Cmdable

type embeddedRedis struct {
	*redis.Client
	server *miniredis.Miniredis
	epoch  string
	stop   chan struct{}
	done   chan struct{}
	once   sync.Once
}

func newEmbeddedRedis() (*embeddedRedis, error) {
	server, err := miniredis.Run()
	if err != nil {
		return nil, err
	}
	store := &embeddedRedis{
		Client: redis.NewClient(&redis.Options{Addr: server.Addr()}), server: server,
		epoch: uuid.NewString(), stop: make(chan struct{}), done: make(chan struct{}),
	}
	go store.advanceClock()
	return store, nil
}

func (store *embeddedRedis) advanceClock() {
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	defer close(store.done)
	previous := time.Now()
	for {
		select {
		case <-ticker.C:
			now := time.Now()
			store.server.FastForward(now.Sub(previous))
			previous = now
		case <-store.stop:
			return
		}
	}
}

func (store *embeddedRedis) Close() error {
	store.once.Do(func() {
		close(store.stop)
		<-store.done
		_ = store.Client.Close()
		store.server.Close()
	})
	return nil
}

// EmbeddedRedisEpoch is fresh for every embedded store, even if its database
// keys are shared with another instance. External stores return an empty epoch.
func EmbeddedRedisEpoch(store Redis) string {
	if embedded, ok := store.(*embeddedRedis); ok {
		return embedded.epoch
	}
	return ""
}

func CloseEmbeddedRedis(store Redis) {
	if embedded, ok := store.(*embeddedRedis); ok {
		_ = embedded.Close()
	}
}

func NewRedis(cfg RedisConfig) (Redis, error) {
	var redisClient Redis

	if cfg.DialTimeoutMills == 0 {
		cfg.DialTimeoutMills = 5000
	}

	if cfg.ReadTimeoutMills == 0 {
		cfg.ReadTimeoutMills = 3000
	}

	if cfg.WriteTimeoutMills == 0 {
		cfg.WriteTimeoutMills = 3000
	}

	switch cfg.RedisType {
	case "standalone", "":
		redisOptions := &redis.Options{
			Addr:         cfg.Address,
			Username:     cfg.Username,
			Password:     cfg.Password,
			DB:           cfg.DB,
			DialTimeout:  time.Duration(cfg.DialTimeoutMills) * time.Millisecond,
			ReadTimeout:  time.Duration(cfg.ReadTimeoutMills) * time.Millisecond,
			WriteTimeout: time.Duration(cfg.WriteTimeoutMills) * time.Millisecond,
		}

		if cfg.UseTLS {
			tlsConfig, err := cfg.TLSConfig()
			if err != nil {
				fmt.Println("failed to init redis tls config:", err)
				os.Exit(1)
			}
			redisOptions.TLSConfig = tlsConfig
		}

		redisClient = redis.NewClient(redisOptions)

	case "cluster":
		redisOptions := &redis.ClusterOptions{
			Addrs:        strings.Split(cfg.Address, ","),
			Username:     cfg.Username,
			Password:     cfg.Password,
			DialTimeout:  time.Duration(cfg.DialTimeoutMills) * time.Millisecond,
			ReadTimeout:  time.Duration(cfg.ReadTimeoutMills) * time.Millisecond,
			WriteTimeout: time.Duration(cfg.WriteTimeoutMills) * time.Millisecond,
		}

		if cfg.UseTLS {
			tlsConfig, err := cfg.TLSConfig()
			if err != nil {
				fmt.Println("failed to init redis tls config:", err)
				os.Exit(1)
			}
			redisOptions.TLSConfig = tlsConfig
		}

		redisClient = redis.NewClusterClient(redisOptions)

	case "sentinel":
		redisOptions := &redis.FailoverOptions{
			MasterName:       cfg.MasterName,
			SentinelAddrs:    strings.Split(cfg.Address, ","),
			Username:         cfg.Username,
			Password:         cfg.Password,
			DB:               cfg.DB,
			SentinelUsername: cfg.SentinelUsername,
			SentinelPassword: cfg.SentinelPassword,
			DialTimeout:      time.Duration(cfg.DialTimeoutMills) * time.Millisecond,
			ReadTimeout:      time.Duration(cfg.ReadTimeoutMills) * time.Millisecond,
			WriteTimeout:     time.Duration(cfg.WriteTimeoutMills) * time.Millisecond,
		}

		if cfg.UseTLS {
			tlsConfig, err := cfg.TLSConfig()
			if err != nil {
				fmt.Println("failed to init redis tls config:", err)
				os.Exit(1)
			}
			redisOptions.TLSConfig = tlsConfig
		}

		redisClient = redis.NewFailoverClient(redisOptions)

	case "miniredis":
		store, err := newEmbeddedRedis()
		if err != nil {
			return nil, fmt.Errorf("failed to init miniredis: %w", err)
		}
		redisClient = store

	default:
		fmt.Println("failed to init redis , redis type is illegal:", cfg.RedisType)
		os.Exit(1)
	}

	err := redisClient.Ping(context.Background()).Err()
	if err != nil {
		fmt.Println("failed to ping redis:", err)
		os.Exit(1)
	}
	return redisClient, nil
}

func MGet(ctx context.Context, r Redis, keys []string) [][]byte {
	var vals [][]byte
	pipe := r.Pipeline()
	for _, key := range keys {
		pipe.Get(ctx, key)
	}
	cmds, _ := pipe.Exec(ctx)

	for i, key := range keys {
		cmd := cmds[i]
		if errors.Is(cmd.Err(), redis.Nil) {
			continue
		}

		if cmd.Err() != nil {
			logger.Errorf("failed to get key: %s, err: %s", key, cmd.Err())
			continue
		}
		val := []byte(cmd.(*redis.StringCmd).Val())
		vals = append(vals, val)
	}

	return vals
}

func MSet(ctx context.Context, r Redis, m map[string]interface{}, expiration time.Duration) error {
	pipe := r.Pipeline()
	for k, v := range m {
		pipe.Set(ctx, k, v, expiration)
	}
	_, err := pipe.Exec(ctx)
	return err
}
