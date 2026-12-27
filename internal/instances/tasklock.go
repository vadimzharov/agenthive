package instances

// tryAgentTaskLock does not wait. The reference count removes entries once
// no reconciler owns or is attempting to acquire an agent's lock.
func (p *Provisioner) tryAgentTaskLock(id string) (func(), bool) {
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

func (p *Provisioner) lockAgentTask(id string) func() {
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
	lock.mu.Lock()
	return func() {
		lock.mu.Unlock()
		p.releaseAgentTaskLockRef(id, lock)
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
