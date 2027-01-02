package instances

import "context"

// tryAgentReconcileLock does not wait. The reference count removes entries
// once no reconciler owns or is attempting to acquire an agent's lock.
func (p *Provisioner) tryAgentReconcileLock(id string) (func(), bool) {
	p.taskLocksMu.Lock()
	if p.taskLocks == nil {
		p.taskLocks = make(map[string]*agentTaskLock)
	}
	lock := p.taskLocks[id]
	if lock == nil {
		lock = &agentTaskLock{}
		p.taskLocks[id] = lock
	}
	lock.refs++
	p.taskLocksMu.Unlock()

	if !lock.mu.TryLock() {
		p.releaseAgentTaskLockRef(id, lock)
		return nil, false
	}
	return func() {
		lock.mu.Unlock()
		p.releaseAgentTaskLockRef(id, lock)
	}, true
}

func (p *Provisioner) lockAgentTaskState(ctx context.Context, id string) (func(), error) {
	p.taskStateLocksMu.Lock()
	if p.taskStateLocks == nil {
		p.taskStateLocks = make(map[string]*agentTaskStateLock)
	}
	lock := p.taskStateLocks[id]
	if lock == nil {
		lock = &agentTaskStateLock{sem: make(chan struct{}, 1)}
		p.taskStateLocks[id] = lock
	}
	lock.refs++
	p.taskStateLocksMu.Unlock()
	select {
	case lock.sem <- struct{}{}:
	case <-ctx.Done():
		p.releaseAgentTaskStateLockRef(id, lock)
		return nil, ctx.Err()
	}
	return func() {
		<-lock.sem
		p.releaseAgentTaskStateLockRef(id, lock)
	}, nil
}

// lockAgentProxySwitch serializes restarts of one agent without contending
// with the task-state lock that its controller needs while applying a request.
func (p *Provisioner) lockAgentProxySwitch(ctx context.Context, id string) (func(), error) {
	p.proxySwitchLocksMu.Lock()
	if p.proxySwitchLocks == nil {
		p.proxySwitchLocks = make(map[string]*agentTaskStateLock)
	}
	lock := p.proxySwitchLocks[id]
	if lock == nil {
		lock = &agentTaskStateLock{sem: make(chan struct{}, 1)}
		p.proxySwitchLocks[id] = lock
	}
	lock.refs++
	p.proxySwitchLocksMu.Unlock()
	select {
	case lock.sem <- struct{}{}:
	case <-ctx.Done():
		p.releaseAgentProxySwitchLockRef(id, lock)
		return nil, ctx.Err()
	}
	return func() {
		<-lock.sem
		p.releaseAgentProxySwitchLockRef(id, lock)
	}, nil
}

func (p *Provisioner) releaseAgentProxySwitchLockRef(id string, lock *agentTaskStateLock) {
	p.proxySwitchLocksMu.Lock()
	defer p.proxySwitchLocksMu.Unlock()
	lock.refs--
	if lock.refs == 0 {
		delete(p.proxySwitchLocks, id)
	}
}

func (p *Provisioner) releaseAgentTaskStateLockRef(id string, lock *agentTaskStateLock) {
	p.taskStateLocksMu.Lock()
	defer p.taskStateLocksMu.Unlock()
	lock.refs--
	if lock.refs == 0 {
		delete(p.taskStateLocks, id)
	}
}

func (p *Provisioner) releaseAgentTaskLockRef(id string, lock *agentTaskLock) {
	p.taskLocksMu.Lock()
	defer p.taskLocksMu.Unlock()
	lock.refs--
	if lock.refs == 0 {
		delete(p.taskLocks, id)
	}
}
