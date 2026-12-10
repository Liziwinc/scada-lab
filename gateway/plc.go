package main

import (
	"fmt"
	"time"

	"github.com/simonvetter/modbus"
)

// PLC — клиент Modbus TCP. Подключение открывается при первом чтении,
// чтобы шлюз мог стартовать раньше контроллера.
type PLC struct {
	url    string
	client *modbus.ModbusClient
}

func NewPLC(url string) *PLC {
	return &PLC{url: url}
}

func (p *PLC) connect() error {
	if p.client != nil {
		return nil
	}

	client, err := modbus.NewClient(&modbus.ClientConfiguration{
		URL:     p.url,
		Timeout: time.Second,
	})
	if err != nil {
		return fmt.Errorf("создание Modbus-клиента: %w", err)
	}
	if err := client.Open(); err != nil {
		_ = client.Close()
		return fmt.Errorf("подключение к ПЛК %q: %w", p.url, err)
	}

	p.client = client
	return nil
}

func (p *PLC) reset() {
	if p.client == nil {
		return
	}
	_ = p.client.Close()
	p.client = nil
}

// Read читает тег и возвращает значение с учётом t.Scale.
func (p *PLC) Read(t *Tag) (float64, error) {
	switch t.RegType {
	case "input", "holding", "coil", "discrete":
	default:
		return 0, fmt.Errorf("неизвестный тип регистра %q", t.RegType)
	}

	if err := p.connect(); err != nil {
		return 0, err
	}

	var (
		value float64
		err   error
	)
	switch t.RegType {
	case "input", "holding":
		regType := modbus.INPUT_REGISTER
		if t.RegType == "holding" {
			regType = modbus.HOLDING_REGISTER
		}
		var raw uint16
		raw, err = p.client.ReadRegister(t.Address, regType)
		value = float64(int16(raw))
	case "coil":
		var on bool
		on, err = p.client.ReadCoil(t.Address)
		if on {
			value = 1
		}
	case "discrete":
		var on bool
		on, err = p.client.ReadDiscreteInput(t.Address)
		if on {
			value = 1
		}
	}
	if err != nil {
		p.reset()
		return 0, err
	}

	return value * t.Scale, nil
}
