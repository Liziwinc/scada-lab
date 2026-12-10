-- Справочник тегов и уставки аварий.

INSERT INTO tags (name, description, unit, reg_type, address, scale) VALUES
    ('reactor_temp', 'Температура в реакторе', '°C', 'input', 0, 0.1),
    ('heater_power', 'Мощность нагревателя (факт)', '%', 'input', 1, 1.0),
    ('cooler_on', 'Охладитель включён', '', 'coil', 0, 1.0),
    ('gas_alarm', 'Датчик загазованности', '', 'discrete', 0, 1.0);

INSERT INTO alarm_limits (tag_id, hi, hi_hi, deadband)
    SELECT id, 80, 90, 2 FROM tags WHERE name = 'reactor_temp';

INSERT INTO alarm_limits (tag_id, alarm_value)
    SELECT id, 1 FROM tags WHERE name = 'gas_alarm';
