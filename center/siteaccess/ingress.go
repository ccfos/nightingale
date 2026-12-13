package siteaccess

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/ccfos/nightingale/v6/front/statik"
	"github.com/gin-gonic/gin"
	"github.com/toolkits/pkg/logger"
	"github.com/toolkits/pkg/runner"
)

// Serve binds the managed surface to a dedicated TLS listener. Even on the
// overlay, callers must present a certificate issued by the ingress CA.
func (s *Service) Serve(ctx context.Context, useFileAssets bool) error {
	if s.cfg.Bind == "" {
		return errors.New("missing managed site listener")
	}
	certificate, err := tls.LoadX509KeyPair(s.cfg.ServerCertFile, s.cfg.ServerKeyFile)
	if err != nil {
		return fmt.Errorf("load site ingress certificate: %w", err)
	}
	ca, err := os.ReadFile(s.cfg.IngressCAFile)
	pool := x509.NewCertPool()
	if err != nil || !pool.AppendCertsFromPEM(ca) {
		return errors.New("load site ingress trust roots")
	}
	var assets http.FileSystem = http.Dir(filepath.Join(runner.Cwd, "pub"))
	if !useFileAssets {
		assets, err = statik.FileSystem()
		if err != nil {
			return fmt.Errorf("load site frontend: %w", err)
		}
	}
	listener, err := net.Listen("tcp", s.cfg.Bind)
	if err != nil {
		return fmt.Errorf("bind managed site listener: %w", err)
	}
	router := gin.New()
	router.Use(gin.Recovery())
	s.Register(router, assets)
	server := &http.Server{
		Handler: router, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second,
		WriteTimeout: 45 * time.Second, IdleTimeout: 60 * time.Second,
		TLSConfig: &tls.Config{
			MinVersion:   tls.VersionTLS12,
			Certificates: []tls.Certificate{certificate},
			ClientAuth:   tls.RequireAndVerifyClientCert,
			ClientCAs:    pool,
		},
	}
	go func() {
		if err := server.ServeTLS(listener, "", ""); err != nil && !errors.Is(err, http.ErrServerClosed) {
			logger.Errorf("managed site ingress stopped: %v", err)
		}
	}()
	go func() {
		<-ctx.Done()
		deadline, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = server.Shutdown(deadline)
	}()
	return nil
}
