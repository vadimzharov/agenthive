package egressproxy

import (
	"context"
	"net"
	"net/netip"
	"sync"
	"time"

	"github.com/vadimzharov/agenthive/internal/egressproxyapi"
)

const maxAgentConnections = 1000

// Registry atomically tracks the pod addresses AgentHive has authorized.
type Registry struct {
	mu          sync.Mutex
	agents      map[netip.Addr]egressproxyapi.Agent
	ready       bool
	draining    bool
	changed     chan struct{}
	waiters     chan struct{}
	waitingByIP map[netip.Addr]int
	connections map[net.Conn]connectionOwner
	counts      map[string]int
}

type connectionOwner struct {
	ip    netip.Addr
	agent string
}

func NewRegistry() *Registry {
	return &Registry{agents: map[netip.Addr]egressproxyapi.Agent{}, changed: make(chan struct{}), waiters: make(chan struct{}, 128), waitingByIP: map[netip.Addr]int{}, connections: map[net.Conn]connectionOwner{}, counts: map[string]int{}}
}

func (r *Registry) Replace(snapshot egressproxyapi.Snapshot) error {
	if err := snapshot.Validate(); err != nil {
		return err
	}
	next := make(map[netip.Addr]egressproxyapi.Agent, len(snapshot.Agents))
	for _, agent := range snapshot.Agents {
		next[agent.IP] = agent
	}
	r.mu.Lock()
	for conn, owner := range r.connections {
		old, ok := next[owner.ip]
		if !ok || old.AgentID != owner.agent {
			delete(r.connections, conn)
			r.counts[owner.agent]--
			_ = conn.Close()
		}
	}
	r.agents, r.ready = next, true
	close(r.changed)
	r.changed = make(chan struct{})
	r.mu.Unlock()
	return nil
}

func (r *Registry) Ready() bool { r.mu.Lock(); defer r.mu.Unlock(); return r.ready && !r.draining }
func (r *Registry) Drain() {
	r.mu.Lock()
	r.draining = true
	close(r.changed)
	r.changed = make(chan struct{})
	r.mu.Unlock()
}

// Identify waits at most five seconds for a newly scheduled pod to arrive.
func (r *Registry) Identify(ctx context.Context, ip netip.Addr) (egressproxyapi.Agent, error) {
	ip = ip.Unmap()
	r.mu.Lock()
	if agent, ok := r.agents[ip]; ok {
		r.mu.Unlock()
		return agent, nil
	}
	if r.waitingByIP[ip] >= 8 {
		r.mu.Unlock()
		return egressproxyapi.Agent{}, ErrWaiterLimit
	}
	r.waitingByIP[ip]++
	r.mu.Unlock()
	defer func() {
		r.mu.Lock()
		r.waitingByIP[ip]--
		if r.waitingByIP[ip] == 0 {
			delete(r.waitingByIP, ip)
		}
		r.mu.Unlock()
	}()
	select {
	case r.waiters <- struct{}{}:
		defer func() { <-r.waiters }()
	default:
		return egressproxyapi.Agent{}, ErrWaiterLimit
	}
	timer := time.NewTimer(5 * time.Second)
	defer timer.Stop()
	for {
		r.mu.Lock()
		agent, ok := r.agents[ip.Unmap()]
		ch := r.changed
		r.mu.Unlock()
		if ok {
			return agent, nil
		}
		select {
		case <-ctx.Done():
			return egressproxyapi.Agent{}, ctx.Err()
		case <-timer.C:
			return egressproxyapi.Agent{}, ErrUnknownAgent
		case <-ch:
		}
	}
}

// Track reserves a connection slot and registers conn for revocation on updates.
func (r *Registry) Track(ip netip.Addr, conn net.Conn) (egressproxyapi.Agent, func(), error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	agent, ok := r.agents[ip.Unmap()]
	if !ok {
		return egressproxyapi.Agent{}, nil, ErrUnknownAgent
	}
	if r.counts[agent.AgentID] >= maxAgentConnections {
		return egressproxyapi.Agent{}, nil, ErrTooManyConnections
	}
	r.connections[conn] = connectionOwner{ip: ip.Unmap(), agent: agent.AgentID}
	r.counts[agent.AgentID]++
	var once sync.Once
	release := func() {
		once.Do(func() {
			r.mu.Lock()
			if owner, ok := r.connections[conn]; ok {
				delete(r.connections, conn)
				r.counts[owner.agent]--
			}
			r.mu.Unlock()
		})
	}
	return agent, release, nil
}

var ErrUnknownAgent = &AddressError{"source address is not a known agent pod; retry after the pod registers"}
var ErrWaiterLimit = &AddressError{"proxy is busy waiting for pod registration; try again later"}
