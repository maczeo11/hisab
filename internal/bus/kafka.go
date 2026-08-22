//go:build kafka

package bus

import (
	"context"
	"encoding/json"
	"log"
	"time"

	"github.com/segmentio/kafka-go"
)

func initKafkaWriter(k *KafkaBus) error {
	w := &kafka.Writer{
		Addr:         kafka.TCP(k.brokers...),
		Topic:        k.topic,
		Balancer:     &kafka.LeastBytes{},
		RequiredAcks: kafka.RequireOne,
		Async:        false,
	}
	k.writer = writerAdapter{w}
	return nil
}

type writerAdapter struct{ *kafka.Writer }

func (w writerAdapter) WriteMessages(ctx context.Context, msgs ...interface{}) error {
	kmsgs := make([]kafka.Message, 0, len(msgs))
	for _, m := range msgs {
		if mm, ok := m.(struct {
			Key   []byte
			Value []byte
		}); ok {
			kmsgs = append(kmsgs, kafka.Message{Key: mm.Key, Value: mm.Value})
		}
	}
	return w.Writer.WriteMessages(ctx, kmsgs...)
}

func httpPublish(_ context.Context, _ []string, _ string, _ string, _ []byte) error { return nil }

func consumeWithKafka(ctx context.Context, k *KafkaBus, reconcile func(context.Context, string) (bool, string)) error {
	r := kafka.NewReader(kafka.ReaderConfig{
		Brokers:        k.brokers,
		Topic:          k.topic,
		GroupID:        "reconciler",
		MinBytes:       1,
		MaxBytes:       10e6,
		CommitInterval: time.Second,
	})
	defer r.Close()
	log.Printf("bus: consuming topic=%s group=reconciler brokers=%v", k.topic, k.brokers)
	for {
		m, err := r.ReadMessage(ctx)
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			log.Printf("bus: read error %v", err)
			time.Sleep(time.Second)
			continue
		}
		var payload map[string]any
		if err := json.Unmarshal(m.Value, &payload); err != nil {
			continue
		}
		pid := ""
		if v, ok := payload["payment_id"].(string); ok {
			pid = v
		} else if v, ok := payload["payload"].(map[string]any); ok {
			if s, ok := v["payment_id"].(string); ok {
				pid = s
			}
		}
		if pid == "" && len(m.Key) > 0 {
			pid = string(m.Key)
		}
		if pid != "" {
			reconcile(ctx, pid)
		}
	}
}
