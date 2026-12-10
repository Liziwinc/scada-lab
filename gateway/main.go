// Шлюз: опрос ПЛК по Modbus TCP, архив и события в PostgreSQL.
package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"os/signal"
	"syscall"
	"time"
)

func env(name, def string) string {
	if value := os.Getenv(name); value != "" {
		return value
	}
	return def
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := run(ctx); err != nil {
		log.Fatal(err)
	}
}

func run(ctx context.Context) error {
	modbusURL := env("MODBUS_URL", "tcp://localhost:5020")
	databaseURL := env("DATABASE_URL", "postgres://scada:scada@localhost:5432/scada")

	interval, err := time.ParseDuration(env("POLL_INTERVAL", "1s"))
	if err != nil {
		return fmt.Errorf("неверный POLL_INTERVAL: %w", err)
	}
	if interval <= 0 {
		return fmt.Errorf("POLL_INTERVAL должен быть положительным")
	}

	store, err := NewStore(ctx, databaseURL)
	if err != nil {
		return err
	}
	defer store.Close()

	tags, err := store.LoadTags(ctx)
	if err != nil {
		return err
	}
	plc := NewPLC(modbusURL)

	log.Printf("Шлюз запущен: ПЛК %s, тегов %d, период опроса %s", modbusURL, len(tags), interval)

	states := make(map[int]State)
	linkUp := false
	errorLogged := false
	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			log.Print("Остановка шлюза")
			return nil
		case <-ticker.C:
			samples, err := readSamples(plc, tags)
			if err != nil {
				if linkUp || !errorLogged {
					log.Printf("Нет связи с ПЛК: %v", err)
					errorLogged = true
				}
				linkUp = false
				continue
			}

			if !linkUp {
				log.Print("Связь с ПЛК установлена")
				linkUp = true
			}
			errorLogged = false
			saveSamples(ctx, store, samples, states)
		}
	}
}

func readSamples(plc *PLC, tags []*Tag) ([]Sample, error) {
	samples := make([]Sample, 0, len(tags))
	for _, tag := range tags {
		if tag.RegType == "calc" {
			continue
		}
		value, err := plc.Read(tag)
		if err != nil {
			return nil, err
		}
		samples = append(samples, Sample{Tag: tag, Value: value})
	}
	return samples, nil
}

func saveSamples(ctx context.Context, store *Store, samples []Sample, states map[int]State) {
	now := time.Now()
	if err := store.SaveSamples(ctx, now, samples); err != nil {
		log.Printf("Ошибка записи измерений: %v", err)
	}

	for _, sample := range samples {
		if sample.Tag.Limits == nil {
			continue
		}
		prev := states[sample.Tag.ID]
		if prev == "" {
			prev = Normal
		}
		state := Evaluate(prev, sample.Value, *sample.Tag.Limits)
		if state == prev {
			continue
		}

		msg := Message(sample.Tag.Description, sample.Tag.Unit, state, sample.Value, *sample.Tag.Limits)
		log.Printf("СОБЫТИЕ %s: %s", state, msg)
		if err := store.SaveEvent(ctx, now, sample.Tag, state, sample.Value, msg); err != nil {
			log.Printf("Ошибка записи события: %v", err)
		}
		states[sample.Tag.ID] = state
	}
}
