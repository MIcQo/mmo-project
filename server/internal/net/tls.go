package net

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"fmt"
	"math/big"
	stdnet "net"
	"time"
)

// TLSConfig builds the listener's TLS configuration.
//
// With certFile and keyFile set it loads that keypair. With both empty it
// generates a self-signed certificate in memory and reports selfSigned = true.
// The generated path is what keeps `make run` and the e2e harness fixture-free;
// it is not a deployment story, and the caller is expected to say so in a log
// line.
//
// There is deliberately no way to run the listener in the clear. Passwords
// cross this socket, and a disable switch is how that regresses quietly.
func TLSConfig(certFile, keyFile string) (cfg *tls.Config, selfSigned bool, err error) {
	if (certFile == "") != (keyFile == "") {
		return nil, false, fmt.Errorf("MMO_TLS_CERT and MMO_TLS_KEY must be set together")
	}

	var cert tls.Certificate
	if certFile != "" {
		cert, err = tls.LoadX509KeyPair(certFile, keyFile)
		if err != nil {
			return nil, false, fmt.Errorf("load keypair: %w", err)
		}
	} else {
		cert, err = selfSignedCert()
		if err != nil {
			return nil, false, fmt.Errorf("generate self-signed certificate: %w", err)
		}
		selfSigned = true
	}

	return &tls.Config{
		Certificates: []tls.Certificate{cert},
		// 1.2 rather than 1.3 because Godot's StreamPeerTLS negotiates through
		// mbedTLS, and the floor there is older than Go's.
		MinVersion: tls.VersionTLS12,
	}, selfSigned, nil
}

// selfSignedCert mints a throwaway P-256 certificate covering localhost. It is
// valid for a year, which outlives any process that would use one.
func selfSignedCert() (tls.Certificate, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return tls.Certificate{}, err
	}

	serialMax := new(big.Int).Lsh(big.NewInt(1), 128)
	serial, err := rand.Int(rand.Reader, serialMax)
	if err != nil {
		return tls.Certificate{}, err
	}

	tmpl := x509.Certificate{
		SerialNumber:          serial,
		Subject:               pkix.Name{Organization: []string{"mmo gameserver (development)"}},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(365 * 24 * time.Hour),
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
		DNSNames:              []string{"localhost"},
		IPAddresses:           []stdnet.IP{stdnet.IPv4(127, 0, 0, 1), stdnet.IPv6loopback},
	}

	der, err := x509.CreateCertificate(rand.Reader, &tmpl, &tmpl, &key.PublicKey, key)
	if err != nil {
		return tls.Certificate{}, err
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}, nil
}
