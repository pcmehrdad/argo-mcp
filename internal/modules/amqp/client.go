package amqp

import (
	"context"
	"crypto/tls"
	"fmt"
	"net"
	"time"
	"unicode/utf8"

	amqp091 "github.com/rabbitmq/amqp091-go"

	"github.com/pcmehrdad/argo-mcp/internal/proxy"
)

const maxBodyBytes = 1 << 20

type session struct {
	conn *amqp091.Connection
	ch   *amqp091.Channel
}

func open(c Credentials) (*session, error) {
	dial, err := proxy.DialContext(c.Proxy, c.Timeout)
	if err != nil {
		return nil, err
	}
	cfg := amqp091.Config{
		Dial: func(network, addr string) (net.Conn, error) {
			ctx, cancel := context.WithTimeout(context.Background(), c.Timeout)
			defer cancel()
			return dial(ctx, network, addr)
		},
		Heartbeat: 10 * time.Second,
		Locale:    "en_US",
		Vhost:     c.Vhost,
	}
	if c.TLS || c.TLSInsecure {
		cfg.TLSClientConfig = &tls.Config{
			InsecureSkipVerify: c.TLSInsecure, //nolint:gosec // instance opt-in
			MinVersion:         tls.VersionTLS12,
		}
	}
	conn, err := amqp091.DialConfig(c.amqpURL(), cfg)
	if err != nil {
		return nil, fmt.Errorf("amqp dial: %w", err)
	}
	ch, err := conn.Channel()
	if err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("amqp channel: %w", err)
	}
	return &session{conn: conn, ch: ch}, nil
}

func (s *session) close() {
	if s == nil {
		return
	}
	if s.ch != nil {
		_ = s.ch.Close()
	}
	if s.conn != nil {
		_ = s.conn.Close()
	}
}

func inspectQueue(s *session, queue string) (amqp091.Queue, error) {
	q, err := s.ch.QueueDeclarePassive(queue, false, false, false, false, nil)
	if err != nil {
		return amqp091.Queue{}, fmt.Errorf("queue %q: %w", queue, err)
	}
	return q, nil
}

func getOne(s *session, queue string, requeue bool) (map[string]any, error) {
	msg, ok, err := s.ch.Get(queue, false)
	if err != nil {
		return nil, err
	}
	if !ok {
		return map[string]any{"queue": queue, "empty": true}, nil
	}
	out := deliveryMap(queue, msg)
	if requeue {
		if err := msg.Nack(false, true); err != nil {
			return nil, fmt.Errorf("requeue: %w", err)
		}
		out["requeued"] = true
		return out, nil
	}
	if err := msg.Ack(false); err != nil {
		return nil, fmt.Errorf("ack: %w", err)
	}
	out["acked"] = true
	return out, nil
}

func publish(ctx context.Context, s *session, exchange, key, contentType string, body []byte, persistent bool) error {
	if err := s.ch.Confirm(false); err != nil {
		return fmt.Errorf("confirm mode: %w", err)
	}
	confirms := s.ch.NotifyPublish(make(chan amqp091.Confirmation, 1))
	mode := amqp091.Transient
	if persistent {
		mode = amqp091.Persistent
	}
	if contentType == "" {
		contentType = "text/plain"
	}
	if err := s.ch.PublishWithContext(ctx, exchange, key, false, false, amqp091.Publishing{
		ContentType:  contentType,
		DeliveryMode: mode,
		Body:         body,
		Timestamp:    time.Now().UTC(),
	}); err != nil {
		return err
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case c, ok := <-confirms:
		if !ok {
			return fmt.Errorf("publisher confirm channel closed")
		}
		if !c.Ack {
			return fmt.Errorf("broker nacked publish")
		}
		return nil
	case <-time.After(10 * time.Second):
		return fmt.Errorf("publisher confirm timeout")
	}
}

func deliveryMap(queue string, msg amqp091.Delivery) map[string]any {
	body := msg.Body
	truncated := false
	if len(body) > maxBodyBytes {
		body = body[:maxBodyBytes]
		truncated = true
	}
	payload := string(body)
	if !utf8.Valid(body) {
		payload = fmt.Sprintf("%x", body)
	}
	return map[string]any{
		"queue":        queue,
		"empty":        false,
		"exchange":     msg.Exchange,
		"routing_key":  msg.RoutingKey,
		"content_type": msg.ContentType,
		"redelivered":  msg.Redelivered,
		"body":         payload,
		"truncated":    truncated,
		"bytes":        len(msg.Body),
	}
}
