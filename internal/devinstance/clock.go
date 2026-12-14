package devinstance

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

const (
	clockPath    = "/clock"
	clockTimeout = 5 * time.Second
)

// SetNow moves the clock of a process instance to now: the clock of the
// fake AEAT, through its control port, and the [dev] now of the broker.
// The broker restarts to read it, because a reload refuses a change to
// [dev]. The manifest then names the new broker.
func SetNow(ctx context.Context, m *Manifest, now time.Time) error {
	body, err := json.Marshal(map[string]time.Time{"now": now})
	if err != nil {
		return err
	}
	cctx, cancel := context.WithTimeout(ctx, clockTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(cctx, http.MethodPost, m.FakeControl+clockPath, bytes.NewReader(body))
	if err != nil {
		return err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return fmt.Errorf("devinstance: set the clock of the fake: %w", err)
	}
	msg, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode >= http.StatusMultipleChoices {
		return fmt.Errorf("devinstance: set the clock of the fake: %s: %s", resp.Status, strings.TrimSpace(string(msg)))
	}

	d := Dir(m.Dir)
	if err := setConfigNow(d, now); err != nil {
		return err
	}
	if err := stop(m.Broker, m.Dir); err != nil {
		return err
	}
	rctx, rcancel := context.WithTimeout(ctx, readyTimeout)
	defer rcancel()
	broker, err := spawn(m.Bin.Aeat, brokerArgs(d), d.Audit(), d.BrokerLog(), brokerEnv(d)...)
	if err != nil {
		return err
	}
	if err := waitBroker(rctx, d, broker); err != nil {
		_ = stop(broker.Process, m.Dir)
		return err
	}
	m.Broker = broker.Process
	return writeManifest(d, m)
}

// brokerArgs are the arguments of the broker of the instance in d.
func brokerArgs(d Dir) []string {
	return []string{"broker", "run", "--config", d.Config()}
}
