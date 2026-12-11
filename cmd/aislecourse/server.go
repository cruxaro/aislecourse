package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"mime"
	"net"
	"net/http"
	"net/netip"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/orivstelq/aislecourse"
)

func serve(address string, out io.Writer) error {
	addr, err := netip.ParseAddrPort(address)
	if err != nil || !addr.Addr().IsLoopback() || addr.Addr().Zone() != "" {
		return errors.New("listen address must be a literal loopback IP and port")
	}
	ln, err := net.Listen("tcp", addr.String())
	if err != nil {
		return err
	}
	defer ln.Close()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	host := ln.Addr().String()
	handler, err := newHandler(host)
	if err != nil {
		return err
	}
	server := &http.Server{
		Handler: handler, BaseContext: func(net.Listener) context.Context { return ctx },
		ReadHeaderTimeout: 2 * time.Second, ReadTimeout: 5 * time.Second,
		WriteTimeout: 8 * time.Second, IdleTimeout: 30 * time.Second, MaxHeaderBytes: 8192,
	}
	if _, err := fmt.Fprintf(out, "Aislecourse is listening at http://%s\n", host); err != nil {
		return err
	}
	finished := make(chan error, 1)
	go func() { finished <- server.Serve(ln) }()
	select {
	case err := <-finished:
		return err
	case <-ctx.Done():
		shutdown, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		return server.Shutdown(shutdown)
	}
}

func newHandler(host string) (http.Handler, error) {
	static, err := fs.Sub(assets, "web")
	if err != nil {
		return nil, err
	}
	sample, err := assets.ReadFile("warehouse.json")
	if err != nil {
		return nil, err
	}
	gate := make(chan struct{}, 1)
	mux := http.NewServeMux()
	mux.Handle("GET /", http.FileServerFS(static))
	mux.HandleFunc("GET /api/scenario", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(sample)
	})
	mux.HandleFunc("POST /api/plan", func(w http.ResponseWriter, r *http.Request) {
		contentType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
		if err != nil || contentType != "application/json" {
			apiError(w, http.StatusUnsupportedMediaType, "use Content-Type application/json")
			return
		}
		select {
		case gate <- struct{}{}:
			defer func() { <-gate }()
		default:
			apiError(w, http.StatusTooManyRequests, "the planner is already working on a request")
			return
		}
		reader := http.MaxBytesReader(w, r.Body, aislecourse.MaxScenarioBytes+1)
		defer reader.Close()
		s, err := aislecourse.Decode(reader)
		if err != nil {
			apiError(w, http.StatusBadRequest, err.Error())
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
		defer cancel()
		result, err := aislecourse.Plan(ctx, s, aislecourse.Options{})
		if err != nil {
			apiError(w, http.StatusInternalServerError, "route verification failed")
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(result)
	})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; object-src 'none'; base-uri 'none'; frame-ancestors 'none'")
		if r.Host != host || (r.Header.Get("Origin") != "" && r.Header.Get("Origin") != "http://"+host) {
			apiError(w, http.StatusForbidden, "use the exact loopback address printed by the server")
			return
		}
		mux.ServeHTTP(w, r)
	}), nil
}

func apiError(w http.ResponseWriter, status int, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": message})
}
