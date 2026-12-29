package mqtt

import (
	"context"
	"errors"
	"maps"
	"net"
	"strings"
	"testing"

	notify "github.com/styxworks/hermes"
)

// rejectedMarker is part of every unusable value, so that no error can quote
// one unnoticed.
const rejectedMarker = "Mk1"

// noDial fails the test if the provider connects.
func noDial(t *testing.T) Dialer {
	t.Helper()
	return dialFunc(func(context.Context, string, string) (net.Conn, error) {
		t.Error("dialled")
		return nil, errors.New("not used")
	})
}

// usableConfig is a configuration that the factory accepts.
func usableConfig(t *testing.T) map[string]any {
	return map[string]any{"dialer": noDial(t), "broker_url": "mqtts://broker.example.com", "topic": "alerts/hermes"}
}

// assertRejected builds the provider from config and checks that it fails with
// a *notify.SettingError for key that does not quote the value.
func assertRejected(t *testing.T, config map[string]any, key string) error {
	t.Helper()
	sender, err := notify.New("mqtt", config)
	var settingErr *notify.SettingError
	if !errors.As(err, &settingErr) {
		t.Errorf("%s: got %v, want a *notify.SettingError", key, err)
		return nil
	}
	if sender != nil {
		t.Errorf("%s: got a sender with the error", key)
	}
	if settingErr.Provider != "mqtt" || settingErr.Key != key {
		t.Errorf("got provider %q key %q, want key %q (%v)", settingErr.Provider, settingErr.Key, key, err)
	}
	if strings.Contains(err.Error(), rejectedMarker) {
		t.Errorf("%s: the error quotes the value: %v", key, err)
	}
	return err
}

func TestFactorySends(t *testing.T) {
	done := make(chan struct{})
	b := newBroker(t, nil, func(s *session) { serve(s); close(done) })
	sender, err := notify.New("MQTT", map[string]any{
		"dialer": loopbackDialer(), "broker_url": "mqtt://" + b.addr, "topic": "alerts/test",
		"allow_plaintext": true, "retain": true, "qos": "0",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := sender.Send(context.Background(), testMessage()); err != nil {
		t.Fatal(err)
	}
	<-done
	if got := b.received(0)[1][0]; got != 0x31 {
		t.Errorf("PUBLISH header %#x", got)
	}
}

func TestFactoryNeedsADialer(t *testing.T) {
	config := usableConfig(t)
	config["dialer"] = rejectedMarker
	err := assertRejected(t, config, "dialer")
	if err != nil && err.Error() != `mqtt: config["dialer"] must be a Dialer` {
		t.Errorf("error %q", err)
	}
	var typedNil *net.Dialer
	for _, value := range []any{nil, typedNil} {
		config["dialer"] = value
		assertRejected(t, config, "dialer")
	}
	if _, err := notify.New("mqtt", nil); err == nil {
		t.Error("a nil config was accepted")
	}
}

// Every validate rule fails in the factory and, for a host that fills Config
// itself, at Send, with the same error.
func TestFactoryAndSendReportTheSameErrors(t *testing.T) {
	long := rejectedMarker + strings.Repeat("a", 65536)
	for name, tt := range map[string]struct {
		key, value string
		set        func(*Config, string)
	}{
		"no url":      {"broker_url", "", func(c *Config, v string) { c.BrokerURL = v }},
		"scheme":      {"broker_url", "tcp://" + rejectedMarker, func(c *Config, v string) { c.BrokerURL = v }},
		"plaintext":   {"broker_url", "mqtt://" + rejectedMarker, func(c *Config, v string) { c.BrokerURL = v }},
		"ws":          {"broker_url", "ws://" + rejectedMarker, func(c *Config, v string) { c.BrokerURL = v }},
		"no topic":    {"topic", "", func(c *Config, v string) { c.Topic = v }},
		"wildcard":    {"topic", rejectedMarker + "/#", func(c *Config, v string) { c.Topic = v }},
		"user name":   {"username", rejectedMarker + "\n", func(c *Config, v string) { c.Username = v }},
		"password":    {"password", rejectedMarker + "\n", func(c *Config, v string) { c.Password = v }},
		"qos":         {"qos", rejectedMarker, func(c *Config, v string) { c.QoS = v }},
		"client id":   {"client_id", long, func(c *Config, v string) { c.ClientID = v }},
		"certificate": {"ca_cert", rejectedMarker, func(c *Config, v string) { c.CACert = v }},
	} {
		t.Run(name, func(t *testing.T) {
			config := usableConfig(t)
			config[tt.key] = tt.value
			factoryErr := assertRejected(t, config, tt.key)

			sender, err := notify.New("mqtt", usableConfig(t))
			if err != nil {
				t.Fatal(err)
			}
			tt.set(&sender.(*Client).cfg, tt.value)
			sendErr := sender.Send(context.Background(), testMessage())
			if factoryErr == nil || sendErr == nil || sendErr.Error() != factoryErr.Error() {
				t.Errorf("factory %v, Send %v", factoryErr, sendErr)
			}
		})
	}
}

// No error of a working configuration quotes a setting or what a dialer says.
func TestSendErrorsDoNotQuoteSettings(t *testing.T) {
	config := map[string]any{
		"dialer": dialFunc(func(context.Context, string, string) (net.Conn, error) {
			return nil, errors.New(rejectedMarker)
		}),
		"broker_url": "wss://" + rejectedMarker + ".example/" + rejectedMarker, "topic": rejectedMarker,
		"username": rejectedMarker, "password": rejectedMarker, "client_id": rejectedMarker,
	}
	sender, err := notify.New("mqtt", maps.Clone(config))
	if err != nil {
		t.Fatal(err)
	}
	sender.(*Client).backoff = 0
	err = sender.Send(context.Background(), testMessage())
	if err == nil || strings.Contains(err.Error(), rejectedMarker) {
		t.Errorf("error %v", err)
	}
}
