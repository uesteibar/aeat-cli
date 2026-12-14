package fakeaeat

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"slices"
	"time"

	"github.com/uesteibar/aeat-cli/internal/nif"
	"github.com/uesteibar/aeat-cli/internal/soap"
)

// DefaultPageSize is the number of items of a Consulta page.
const DefaultPageSize = 1000

// States of an item.
const (
	StatePending  = "P"
	StateAccessed = "A"
)

// Scenario is the state of the fake AEAT, as a JSON file.
type Scenario struct {
	Now            time.Time       `json:"now"`
	PageSize       int             `json:"page_size,omitempty"`
	Census         []Person        `json:"census"`
	Authorizations []Authorization `json:"authorizations"`
	Items          []Item          `json:"items"`
	Filings        []Filing        `json:"filings,omitempty"`
}

// Filing is a filed declaration of NIF, for ConsultaExt and the receipt
// host. Model is in our form (036, not C36). The CSV is fictitious.
type Filing struct {
	NIF             string    `json:"nif"`
	Model           string    `json:"model"`
	Year            string    `json:"year"`
	Period          string    `json:"period"`
	CSV             string    `json:"csv"`
	File            string    `json:"file"`
	Receipt         string    `json:"receipt"`
	PreviousReceipt string    `json:"previous_receipt,omitempty"`
	FiledAt         time.Time `json:"filed_at"`
}

// Person is a NIF the AEAT knows. A Consulta for any other NIF gives 01.
type Person struct {
	NIF  string `json:"nif"`
	Name string `json:"name"`
}

// CensusName is the name of n in the census of the scenario, or "".
func (sc *Scenario) CensusName(n string) string {
	for _, p := range sc.Census {
		if p.NIF == n {
			return p.Name
		}
	}
	return ""
}

// Authorization lets Holder act for NIF: "A" apoderado, "S" sucesor.
type Authorization struct {
	Holder string `json:"holder"`
	NIF    string `json:"nif"`
	Type   string `json:"type"`
}

// Item is a notification ("N") or a communication ("C") for NIF. The role
// in a Consulta is not stored: it is "T" when the certificate holder asks
// for their own items and "A" when they ask as an authorized person, as the
// AEAT does.
type Item struct {
	ID            string    `json:"id"`
	Type          string    `json:"type"`
	NIF           string    `json:"nif"`
	Subject       string    `json:"subject"`
	MadeAvailable time.Time `json:"made_available"`
	State         string    `json:"state"`
	AccessedAt    time.Time `json:"accessed_at,omitzero"`
	Annulled      bool      `json:"annulled,omitempty"` // communications only
}

//go:embed default-scenario.json
var defaultScenario []byte

// Default returns a fresh copy of the embedded scenario.
func Default() *Scenario {
	sc, err := ParseScenario(defaultScenario)
	if err != nil {
		panic(fmt.Sprintf("fakeaeat: embedded scenario: %v", err))
	}
	return sc
}

// ParseScenario reads and checks a JSON scenario.
func ParseScenario(b []byte) (*Scenario, error) {
	var sc Scenario
	if err := json.Unmarshal(b, &sc); err != nil {
		return nil, fmt.Errorf("fakeaeat: scenario: %w", err)
	}
	if err := sc.Validate(); err != nil {
		return nil, err
	}
	return &sc, nil
}

// Validate checks the scenario.
func (sc *Scenario) Validate() error {
	if sc.PageSize < 0 {
		return fmt.Errorf("fakeaeat: page_size %d", sc.PageSize)
	}
	census := map[string]bool{}
	for _, p := range sc.Census {
		if !nif.Valid(p.NIF) {
			return fmt.Errorf("fakeaeat: census: not a NIF: %s", nif.Mask(p.NIF))
		}
		census[p.NIF] = true
	}
	for _, a := range sc.Authorizations {
		if !census[a.Holder] || !census[a.NIF] {
			return fmt.Errorf("fakeaeat: authorization of %s for %s: NIF outside the census", nif.Mask(a.Holder), nif.Mask(a.NIF))
		}
		if a.Type != string(soap.Apoderado) && a.Type != string(soap.Sucesor) {
			return fmt.Errorf("fakeaeat: authorization type %q", a.Type)
		}
	}
	seen := map[string]bool{}
	for _, it := range sc.Items {
		if !soap.ValidIdentifier(it.ID) || seen[it.ID] {
			return fmt.Errorf("fakeaeat: item id %q is not 13 digits or is repeated", it.ID)
		}
		seen[it.ID] = true
		if it.Type != string(soap.TipoNotificacion) && it.Type != string(soap.TipoComunicacion) {
			return fmt.Errorf("fakeaeat: item %s: type %q", it.ID, it.Type)
		}
		if it.State != StatePending && it.State != StateAccessed {
			return fmt.Errorf("fakeaeat: item %s: state %q", it.ID, it.State)
		}
		if !census[it.NIF] {
			return fmt.Errorf("fakeaeat: item %s: NIF outside the census", it.ID)
		}
		if it.Annulled && it.Type != string(soap.TipoComunicacion) {
			return fmt.Errorf("fakeaeat: item %s: only a communication can be annulled", it.ID)
		}
		if it.MadeAvailable.IsZero() {
			return fmt.Errorf("fakeaeat: item %s: no made_available", it.ID)
		}
	}
	receipts, csvs := map[string]bool{}, map[string]bool{}
	for _, f := range sc.Filings {
		if !soap.ValidReceipt(f.Receipt) || receipts[f.Receipt] {
			return fmt.Errorf("fakeaeat: filing receipt %q is not 13 digits or is repeated", f.Receipt)
		}
		receipts[f.Receipt] = true
		if !census[f.NIF] {
			return fmt.Errorf("fakeaeat: filing %s: NIF outside the census", f.Receipt)
		}
		if !slices.Contains(soap.Models, f.Model) || f.Year == "" || f.Period == "" || f.FiledAt.IsZero() {
			return fmt.Errorf("fakeaeat: filing %s: model, year, period or filed_at", f.Receipt)
		}
		if f.CSV == "" || csvs[f.CSV] {
			return fmt.Errorf("fakeaeat: filing %s: the csv is empty or repeated", f.Receipt)
		}
		csvs[f.CSV] = true
	}
	return nil
}

// MovedTo returns a copy of the scenario whose now falls on the day of t in
// Madrid. Every date moves by the same number of calendar days, at the same
// Madrid clock time, so each item keeps its age. A broker that uses the
// real clock, as in pre-production, then agrees with the fake.
func (sc *Scenario) MovedTo(t time.Time) *Scenario {
	day := func(t time.Time) time.Time {
		y, m, d := t.In(soap.Madrid).Date()
		return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
	}
	days := int(day(t).Sub(day(sc.Now)).Hours() / 24)
	move := func(t time.Time) time.Time {
		if t.IsZero() {
			return t
		}
		return t.In(soap.Madrid).AddDate(0, 0, days)
	}
	c := sc.clone()
	c.Now = move(sc.Now)
	for i := range c.Items {
		c.Items[i].MadeAvailable = move(c.Items[i].MadeAvailable)
		c.Items[i].AccessedAt = move(c.Items[i].AccessedAt)
	}
	return c
}

func (sc *Scenario) clone() *Scenario {
	c := *sc
	c.Census = append([]Person(nil), sc.Census...)
	c.Authorizations = append([]Authorization(nil), sc.Authorizations...)
	c.Items = append([]Item(nil), sc.Items...)
	c.Filings = append([]Filing(nil), sc.Filings...)
	return &c
}
