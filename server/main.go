// AudioLink serves a private WSS rendezvous endpoint and IPv4 STUN Binding.
package main

import (
	"crypto/tls"
	"flag"
	"io"
	"log"
	"net"
	"net/http"
	"time"
)

func main() {
	wss := flag.String("wss", "0.0.0.0:18443", "IPv4 WSS listen address")
	udp := flag.String("stun", "0.0.0.0:3478", "IPv4 STUN Binding listen address")
	cert := flag.String("cert", "", "TLS certificate chain PEM")
	key := flag.String("key", "", "TLS private key PEM")
	flag.Parse()
	if *cert == "" || *key == "" {
		log.Fatal("both -cert and -key are required")
	}
	pair, err := tls.LoadX509KeyPair(*cert, *key)
	if err != nil {
		log.Fatal("cannot load TLS certificate and key: ", err)
	}
	tcp, err := net.Listen("tcp4", *wss)
	if err != nil {
		log.Fatal(err)
	}
	addr, err := net.ResolveUDPAddr("udp4", *udp)
	if err != nil {
		log.Fatal(err)
	}
	socket, err := net.ListenUDP("udp4", addr)
	if err != nil {
		log.Fatal(err)
	}
	server := &http.Server{
		Handler:           routes(),
		ReadHeaderTimeout: 5 * time.Second,
		WriteTimeout:      10 * time.Second,
		IdleTimeout:       30 * time.Second,
		MaxHeaderBytes:    8192,
		TLSConfig:         &tls.Config{Certificates: []tls.Certificate{pair}, MinVersion: tls.VersionTLS12},
		// Avoid recording peer addresses and request input in journald.
		ErrorLog: log.New(io.Discard, "", 0),
	}
	go func() { log.Fatal(serveSTUN(socket)) }()
	log.Print("AudioLink WSS and STUN Binding started")
	log.Fatal(server.ServeTLS(tcp, "", ""))
}

func routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, "ok\n") })
	mux.Handle("GET /ws", &hub{rooms: make(map[string]*room), slots: make(chan struct{}, 32)})
	return mux
}
