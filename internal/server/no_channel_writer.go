package server

import (
	"context"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/moni-ai/moni-aigate/internal/telemetry"
)

const noChannelFlushInterval = 5 * time.Second
const noChannelFlushTimeout = 3 * time.Second

type noChannelWriter struct {
	pool      *pgxpool.Pool
	log       *telemetry.Logger
	instance  string
	startedAt time.Time

	mu       sync.Mutex
	pending  map[int64]int64
	flushing map[int64]int64
	closed   bool
	dropped  uint64
	wake     chan struct{}
	done     chan struct{}
	once     sync.Once
}

func newNoChannelWriter(pool *pgxpool.Pool, log *telemetry.Logger) *noChannelWriter {
	writer := &noChannelWriter{
		pool: pool, log: log, instance: uuid.NewString(), startedAt: time.Now().UTC(),
		pending: map[int64]int64{}, wake: make(chan struct{}, 1), done: make(chan struct{}),
	}
	go writer.run()
	return writer
}

func (s *Server) StartNoChannelWriter() {
	s.noChannel = newNoChannelWriter(s.Pool, s.Log)
}

func (s *Server) CloseNoChannelWriter() {
	s.noChannel.close()
}

func (writer *noChannelWriter) record(at time.Time) {
	if writer == nil || writer.pool == nil {
		return
	}
	minute := at.Unix() / 60
	writer.mu.Lock()
	if writer.closed {
		writer.mu.Unlock()
		return
	}
	writer.pending[minute]++
	writer.mu.Unlock()
	select {
	case writer.wake <- struct{}{}:
	default:
	}
}

func (writer *noChannelWriter) run() {
	defer close(writer.done)
	ticker := time.NewTicker(noChannelFlushInterval)
	defer ticker.Stop()
	for {
		select {
		case <-writer.wake:
		case <-ticker.C:
		}
		writer.mu.Lock()
		closed := writer.closed
		writer.mu.Unlock()
		if closed {
			return
		}
		writer.flush()
	}
}

func (writer *noChannelWriter) flush() {
	writer.mu.Lock()
	if len(writer.pending) == 0 {
		writer.mu.Unlock()
		return
	}
	batch := writer.pending
	writer.pending = map[int64]int64{}
	writer.flushing = batch
	writer.mu.Unlock()

	err := writer.write(batch)
	writer.mu.Lock()
	writer.flushing = nil
	if err != nil {
		for minute, count := range batch {
			writer.pending[minute] += count
		}
		writer.dropped++
	}
	writer.mu.Unlock()
	if err != nil && writer.log != nil {
		writer.log.Write(telemetry.Record{Stage: "no_channel_alert", Code: "write_failed"})
	}
}

func (writer *noChannelWriter) write(batch map[int64]int64) error {
	ctx, cancel := context.WithTimeout(context.Background(), noChannelFlushTimeout)
	defer cancel()
	tx, err := writer.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	for minute, count := range batch {
		if _, err = tx.Exec(ctx, `INSERT INTO gateway_no_channel_minutes(instance_id,minute,count) VALUES($1,$2,$3)
			ON CONFLICT(instance_id,minute) DO UPDATE SET count=gateway_no_channel_minutes.count+EXCLUDED.count,updated_at=clock_timestamp()`,
			writer.instance, time.Unix(minute*60, 0).UTC(), count); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

func (writer *noChannelWriter) close() {
	if writer == nil {
		return
	}
	writer.once.Do(func() {
		writer.mu.Lock()
		writer.closed = true
		writer.mu.Unlock()
		select {
		case writer.wake <- struct{}{}:
		default:
		}
		<-writer.done
		writer.flush()
	})
}
