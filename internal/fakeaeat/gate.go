package fakeaeat

import (
	"sync"

	"github.com/uesteibar/aeat-cli/internal/soap"
)

// gateCalls is the most calls that a gate reports before a test reads.
const gateCalls = 64

// Gate holds the calls of one SOAP service until Release. A test waits for
// what happens to a held call, in place of a delay.
type Gate struct {
	op        soap.Service
	arrived   chan struct{}
	abandoned chan struct{}
	open      chan struct{}
	release   sync.Once
}

// Hold holds every call of op from now until Release.
func (s *Server) Hold(op soap.Service) *Gate {
	g := &Gate{op: op, arrived: make(chan struct{}, gateCalls), abandoned: make(chan struct{}, gateCalls), open: make(chan struct{})}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.gates = append(s.gates, g)
	return g
}

// Arrived gives one value for each call that the gate holds.
func (g *Gate) Arrived() <-chan struct{} { return g.arrived }

// Abandoned gives one value for each held call that its client gave up,
// once that call is in the call log.
func (g *Gate) Abandoned() <-chan struct{} { return g.abandoned }

// Release lets the held calls go on, and holds no more.
func (g *Gate) Release() { g.release.Do(func() { close(g.open) }) }

// gate is the gate that holds a call of op now, or nil.
func (s *Server) gate(op soap.Service) *Gate {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, g := range s.gates {
		if g.op != op {
			continue
		}
		select {
		case <-g.open:
		default:
			return g
		}
	}
	return nil
}
