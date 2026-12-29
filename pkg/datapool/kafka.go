package datapool

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"time"

	"github.com/10wvw01/node-scheduler/common/ipc"
	"github.com/segmentio/kafka-go"
)

type KafkaPublisher struct{ writer *kafka.Writer }

func OpenKafka(ctx context.Context, timeout time.Duration) (*KafkaPublisher, error) {
	brokers := strings.Split(os.Getenv("KAFKA_BROKERS"), ",")
	topic := os.Getenv("KAFKA_EVENT_TOPIC")
	if brokers[0] == "" || topic == "" {
		return nil, errors.New("KAFKA_BROKERS and KAFKA_EVENT_TOPIC required")
	}
	probe, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	conn, err := kafka.DialLeader(probe, "tcp", brokers[0], topic, 0)
	if err != nil {
		return nil, err
	}
	conn.Close()
	return &KafkaPublisher{writer: &kafka.Writer{
		Addr: kafka.TCP(brokers...), Topic: topic,
		Balancer: &kafka.Hash{}, RequiredAcks: kafka.RequireAll,
		BatchSize: 1, MaxAttempts: 1, WriteTimeout: timeout,
	}}, nil
}

type kafkaEvent struct {
	Version      string       `json:"version"`
	RequestID    string       `json:"request_id"`
	ConfigDigest string       `json:"config_digest"`
	Event        ipc.EventDTO `json:"event"`
}

func (p *KafkaPublisher) Publish(ctx context.Context, request, digest string, ev ipc.EventDTO) error {
	b, err := json.Marshal(kafkaEvent{"1", request, digest, ev})
	if err != nil {
		return err
	}
	return p.writer.WriteMessages(ctx, kafka.Message{Key: []byte(request), Value: b})
}

func (p *KafkaPublisher) Close() error { return p.writer.Close() }
