package main

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Store — хранилище измерений, событий и справочника тегов.
type Store struct {
	pool *pgxpool.Pool
}

func NewStore(ctx context.Context, url string) (*Store, error) {
	pool, err := pgxpool.New(ctx, url)
	if err != nil {
		return nil, fmt.Errorf("создание пула соединений: %w", err)
	}

	var pingErr error
	for range 30 {
		if pingErr = pool.Ping(ctx); pingErr == nil {
			return &Store{pool: pool}, nil
		}
		select {
		case <-ctx.Done():
			pool.Close()
			return nil, ctx.Err()
		case <-time.After(time.Second):
		}
	}

	pool.Close()
	return nil, fmt.Errorf("база данных недоступна: %w", pingErr)
}

func (s *Store) Close() {
	if s != nil && s.pool != nil {
		s.pool.Close()
	}
}

func (s *Store) LoadTags(ctx context.Context) ([]*Tag, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT t.id, t.name, t.description, t.unit, t.reg_type, t.address, t.scale,
		       a.tag_id, a.lo_lo, a.lo, a.hi, a.hi_hi,
		       COALESCE(a.deadband, 0), a.alarm_value
		FROM tags t
		LEFT JOIN alarm_limits a ON a.tag_id = t.id
		ORDER BY t.id`)
	if err != nil {
		return nil, fmt.Errorf("запрос тегов: %w", err)
	}
	defer rows.Close()

	tags := make([]*Tag, 0, 16)
	for rows.Next() {
		var (
			tag        Tag
			limitTagID *int
			loLo, lo   *float64
			hi, hiHi   *float64
			deadband   float64
			alarmValue *float64
		)
		if err := rows.Scan(
			&tag.ID,
			&tag.Name,
			&tag.Description,
			&tag.Unit,
			&tag.RegType,
			&tag.Address,
			&tag.Scale,
			&limitTagID,
			&loLo,
			&lo,
			&hi,
			&hiHi,
			&deadband,
			&alarmValue,
		); err != nil {
			return nil, fmt.Errorf("чтение тега: %w", err)
		}

		if limitTagID != nil {
			tag.Limits = &Limits{
				LoLo:       loLo,
				Lo:         lo,
				Hi:         hi,
				HiHi:       hiHi,
				Deadband:   deadband,
				AlarmValue: alarmValue,
			}
		}
		tags = append(tags, &tag)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("перебор тегов: %w", err)
	}

	return tags, nil
}

func (s *Store) SaveSamples(ctx context.Context, ts time.Time, samples []Sample) error {
	if len(samples) == 0 {
		return nil
	}

	batch := &pgx.Batch{}
	for _, sample := range samples {
		batch.Queue(
			`INSERT INTO measurements (time, tag_id, value) VALUES ($1, $2, $3)`,
			ts,
			sample.Tag.ID,
			sample.Value,
		)
	}

	if err := s.pool.SendBatch(ctx, batch).Close(); err != nil {
		return fmt.Errorf("запись измерений: %w", err)
	}
	return nil
}

func (s *Store) SaveEvent(ctx context.Context, ts time.Time, t *Tag, st State, v float64, msg string) error {
	_, err := s.pool.Exec(ctx,
		`INSERT INTO events (time, tag_id, state, value, message) VALUES ($1, $2, $3, $4, $5)`,
		ts,
		t.ID,
		string(st),
		v,
		msg,
	)
	if err != nil {
		return fmt.Errorf("запись события: %w", err)
	}
	return nil
}
