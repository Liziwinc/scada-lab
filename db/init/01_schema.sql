CREATE TABLE tags (
    id          serial PRIMARY KEY,
    name        text UNIQUE NOT NULL,
    description text NOT NULL,
    unit        text NOT NULL DEFAULT '',
    reg_type    text NOT NULL CHECK (reg_type IN ('coil', 'discrete', 'holding', 'input', 'calc')),
    address     int  NOT NULL CHECK (address >= 0),
    scale       double precision NOT NULL DEFAULT 1.0   -- value = raw * scale
);

-- Архив измерений, уставки, журнал событий и команды.

CREATE TABLE measurements (
    time   timestamptz NOT NULL DEFAULT now(),
    tag_id int NOT NULL REFERENCES tags(id),
    value  double precision NOT NULL
);

CREATE INDEX measurements_tag_time_idx ON measurements (tag_id, time DESC);

CREATE TABLE alarm_limits (
    tag_id      int PRIMARY KEY REFERENCES tags(id),
    lo_lo       double precision,
    lo          double precision,
    hi          double precision,
    hi_hi       double precision,
    deadband    double precision NOT NULL DEFAULT 1.0,
    alarm_value double precision
);

CREATE TABLE events (
    id       bigserial PRIMARY KEY,
    time     timestamptz NOT NULL DEFAULT now(),
    tag_id   int NOT NULL REFERENCES tags(id),
    state    text NOT NULL CHECK (state IN ('NORMAL', 'LO_LO', 'LO', 'HI', 'HI_HI', 'ALARM')),
    value    double precision NOT NULL,
    message  text NOT NULL,
    acked_at timestamptz
);

CREATE INDEX events_time_idx ON events (time DESC);

CREATE TABLE commands (
    id     bigserial PRIMARY KEY,
    time   timestamptz NOT NULL DEFAULT now(),
    tag_id int NOT NULL REFERENCES tags(id),
    value  double precision NOT NULL,
    source text NOT NULL
);

-- Текущие значения и уведомление о новых событиях.

CREATE VIEW current_values AS
SELECT DISTINCT ON (t.id)
       t.name, t.description, m.value, t.unit, m.time
FROM tags t
LEFT JOIN measurements m ON m.tag_id = t.id
ORDER BY t.id, m.time DESC;

CREATE FUNCTION notify_event() RETURNS trigger AS $$
BEGIN
    PERFORM pg_notify('events', json_build_object(
        'id', NEW.id,
        'time', NEW.time,
        'tag', (SELECT name FROM tags WHERE id = NEW.tag_id),
        'state', NEW.state,
        'value', NEW.value,
        'message', NEW.message
    )::text);
    RETURN NEW;
END;
$$ LANGUAGE plpgsql;

CREATE TRIGGER events_notify AFTER INSERT ON events
FOR EACH ROW EXECUTE FUNCTION notify_event();
