package mqtt

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"os"
	"time"

	paho "github.com/eclipse/paho.mqtt.golang"
)

type PahoClient struct {
	client paho.Client
}

type PahoClientOptions struct {
	Username  string
	Password  string
	TLSConfig *tls.Config
}

type TLSFiles struct {
	CAFile             string
	CertFile           string
	KeyFile            string
	ServerName         string
	InsecureSkipVerify bool
}

func NewPahoClient(brokerURL string, clientID string) *PahoClient {
	return NewPahoClientWithOptions(brokerURL, clientID, PahoClientOptions{})
}

func NewPahoClientWithOptions(brokerURL string, clientID string, options PahoClientOptions) *PahoClient {
	return &PahoClient{client: paho.NewClient(newPahoClientOptions(brokerURL, clientID, options))}
}

func newPahoClientOptions(brokerURL string, clientID string, options PahoClientOptions) *paho.ClientOptions {
	opts := paho.NewClientOptions().
		AddBroker(brokerURL).
		SetClientID(clientID).
		SetCleanSession(true).
		SetAutoReconnect(true).
		SetConnectTimeout(10 * time.Second)
	if options.Username != "" {
		opts.SetUsername(options.Username)
	}
	if options.Password != "" {
		opts.SetPassword(options.Password)
	}
	if options.TLSConfig != nil {
		opts.SetTLSConfig(options.TLSConfig)
	}
	return opts
}

func LoadTLSConfig(files TLSFiles) (*tls.Config, error) {
	cfg := &tls.Config{
		MinVersion:         tls.VersionTLS12,
		ServerName:         files.ServerName,
		InsecureSkipVerify: files.InsecureSkipVerify,
	}
	if files.CAFile != "" {
		pem, err := os.ReadFile(files.CAFile)
		if err != nil {
			return nil, fmt.Errorf("read mqtt tls CA file: %w", err)
		}
		pool := x509.NewCertPool()
		if !pool.AppendCertsFromPEM(pem) {
			return nil, fmt.Errorf("read mqtt tls CA file: no PEM certificates found")
		}
		cfg.RootCAs = pool
	}
	if files.CertFile != "" || files.KeyFile != "" {
		cert, err := tls.LoadX509KeyPair(files.CertFile, files.KeyFile)
		if err != nil {
			return nil, fmt.Errorf("load mqtt tls client certificate: %w", err)
		}
		cfg.Certificates = []tls.Certificate{cert}
	}
	return cfg, nil
}

func (p *PahoClient) Connect(ctx context.Context) error {
	return waitToken(ctx, p.client.Connect())
}

func (p *PahoClient) Disconnect(context.Context) error {
	p.client.Disconnect(250)
	return nil
}

func (p *PahoClient) Subscribe(ctx context.Context, topic string, qos byte, handler func(Message)) error {
	token := p.client.Subscribe(topic, qos, func(_ paho.Client, msg paho.Message) {
		handler(Message{
			Topic:   msg.Topic(),
			Payload: append([]byte(nil), msg.Payload()...),
			QoS:     msg.Qos(),
			Retain:  msg.Retained(),
		})
	})
	return waitToken(ctx, token)
}

func (p *PahoClient) Publish(ctx context.Context, msg Message) error {
	return waitToken(ctx, p.client.Publish(msg.Topic, msg.QoS, msg.Retain, msg.Payload))
}

func waitToken(ctx context.Context, token paho.Token) error {
	select {
	case <-token.Done():
		if err := token.Error(); err != nil {
			return err
		}
		return nil
	case <-ctx.Done():
		return fmt.Errorf("mqtt operation timed out: %w", ctx.Err())
	}
}
