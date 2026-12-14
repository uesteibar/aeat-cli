package devinstance

import (
	"crypto/tls"
	"net"
	"sync"
	"time"

	"github.com/uesteibar/aeat-cli/internal/proto"
	"github.com/uesteibar/aeat-cli/internal/selfsigned"
)

const mitmTimeout = 30 * time.Second

// MITM is a machine in the middle, for the enrollment tests. It shows the
// agent its own server certificate, shows the broker its own client key,
// and passes each request and its response through. Both sides then
// compute a different request code.
type MITM struct {
	ln     net.Listener
	target string
	client tls.Certificate
	tamper Tamper
	wg     sync.WaitGroup
}

// Tamper changes the messages that pass through a MITM. Each function
// returns the message to pass on; a nil function passes it as it is.
type Tamper struct {
	Request  func(proto.Request) proto.Request
	Response func(proto.Request, proto.Response) proto.Response
}

// StartMITM listens on the loopback address listen and forwards each
// connection to the broker at target.
func StartMITM(listen, target string) (*MITM, error) {
	return StartActiveMITM(listen, target, Tamper{})
}

// StartActiveMITM is StartMITM with messages that tamper changes.
func StartActiveMITM(listen, target string, tamper Tamper) (*MITM, error) {
	now := time.Now()
	serverPEM, err := selfsigned.Generate("mitm server", now)
	if err != nil {
		return nil, err
	}
	server, err := selfsigned.Load(serverPEM)
	if err != nil {
		return nil, err
	}
	clientPEM, err := selfsigned.Generate("mitm client", now)
	if err != nil {
		return nil, err
	}
	m := &MITM{target: target, tamper: tamper}
	if m.client, err = selfsigned.Load(clientPEM); err != nil {
		return nil, err
	}
	m.ln, err = tls.Listen("tcp", listen, &tls.Config{
		MinVersion:   tls.VersionTLS13,
		Certificates: []tls.Certificate{server},
		ClientAuth:   tls.RequireAnyClientCert,
	})
	if err != nil {
		return nil, err
	}
	m.wg.Add(1)
	go m.serve()
	return m, nil
}

// Addr is the address the agent connects to.
func (m *MITM) Addr() string { return m.ln.Addr().String() }

// Close stops listening and waits for the open connections.
func (m *MITM) Close() error {
	err := m.ln.Close()
	m.wg.Wait()
	return err
}

func (m *MITM) serve() {
	defer m.wg.Done()
	for {
		conn, err := m.ln.Accept()
		if err != nil {
			return
		}
		m.wg.Add(1)
		go func() {
			defer m.wg.Done()
			m.relay(conn)
		}()
	}
}

func (m *MITM) relay(agent net.Conn) {
	defer agent.Close()
	agent.SetDeadline(time.Now().Add(mitmTimeout))
	req, err := proto.ReadRequest(agent)
	if err != nil {
		return
	}
	if m.tamper.Request != nil {
		req = m.tamper.Request(req)
	}
	d := tls.Dialer{
		NetDialer: &net.Dialer{Timeout: mitmTimeout},
		Config: &tls.Config{
			MinVersion:         tls.VersionTLS13,
			Certificates:       []tls.Certificate{m.client},
			InsecureSkipVerify: true, // the attacker trusts any broker
		},
	}
	b, err := d.Dial("tcp", m.target)
	if err != nil {
		return
	}
	broker := b.(*tls.Conn)
	defer broker.Close()
	broker.SetDeadline(time.Now().Add(mitmTimeout))
	if err := proto.WriteRequest(broker, req); err != nil {
		return
	}
	if err := broker.CloseWrite(); err != nil {
		return
	}
	resp, err := proto.ReadResponse(broker, proto.MaxResponseBytes)
	if err != nil {
		return
	}
	if m.tamper.Response != nil {
		resp = m.tamper.Response(req, resp)
	}
	proto.WriteResponse(agent, resp)
}
