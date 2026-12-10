package main

import "fmt"

// Evaluate возвращает новое состояние тега с учётом зоны возврата.
func Evaluate(prev State, v float64, l Limits) State {
	if l.AlarmValue != nil {
		if v == *l.AlarmValue {
			return Alarm
		}
		return Normal
	}

	if l.HiHi != nil {
		inAlarm := v >= *l.HiHi
		inDeadband := prev == HiHi && v > *l.HiHi-l.Deadband
		if inAlarm || inDeadband {
			return HiHi
		}
	}

	if l.Hi != nil {
		inAlarm := v >= *l.Hi
		wasHigher := prev == Hi || prev == HiHi
		inDeadband := wasHigher && v > *l.Hi-l.Deadband
		if inAlarm || inDeadband {
			return Hi
		}
	}

	if l.LoLo != nil {
		inAlarm := v <= *l.LoLo
		inDeadband := prev == LoLo && v < *l.LoLo+l.Deadband
		if inAlarm || inDeadband {
			return LoLo
		}
	}

	if l.Lo != nil {
		inAlarm := v <= *l.Lo
		wasLower := prev == Lo || prev == LoLo
		inDeadband := wasLower && v < *l.Lo+l.Deadband
		if inAlarm || inDeadband {
			return Lo
		}
	}

	return Normal
}

// Message формирует текст события для журнала.
func Message(desc, unit string, s State, v float64, l Limits) string {
	switch s {
	case HiHi:
		return limitMessage(desc, "АВАРИЯ, превышен предел HH", l.HiHi, v, unit)
	case Hi:
		return limitMessage(desc, "превышен предел H", l.Hi, v, unit)
	case Lo:
		return limitMessage(desc, "ниже предела L", l.Lo, v, unit)
	case LoLo:
		return limitMessage(desc, "АВАРИЯ, ниже предела LL", l.LoLo, v, unit)
	case Alarm:
		return fmt.Sprintf("%s: АВАРИЯ", desc)
	default:
		return fmt.Sprintf("%s: возврат в норму (%s)", desc, formatValue(v, unit))
	}
}

func limitMessage(desc, text string, limit *float64, v float64, unit string) string {
	if limit == nil {
		return fmt.Sprintf("%s: %s (%s)", desc, text, formatValue(v, unit))
	}
	return fmt.Sprintf("%s: %s=%.1f (%s)", desc, text, *limit, formatValue(v, unit))
}

func formatValue(v float64, unit string) string {
	if unit == "" {
		return fmt.Sprintf("%.1f", v)
	}
	return fmt.Sprintf("%.1f %s", v, unit)
}
