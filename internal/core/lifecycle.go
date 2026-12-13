package core

import (
	"errors"
	"sync"
	"time"
)

// sleepRuntime holds desired and observed sleep state under Core.mu.
// sleepMu serializes platform callbacks while Core.mu is released.
type sleepRuntime struct {
	sleep       func(bool) error
	sleepError  string
	sleepMu     sync.Mutex
	sleepWanted bool
	sleepHeld   bool
}

func (c *Core) updateSleep(hold bool) {
	if hold == c.sleepState.sleepHeld && hold == c.sleepState.sleepWanted {
		return
	}
	c.sleepState.sleepWanted = hold
	c.mu.Unlock()
	c.sleepState.sleepMu.Lock()
	c.mu.Lock()
	desired := c.sleepState.sleepWanted
	if desired == c.sleepState.sleepHeld {
		c.sleepState.sleepMu.Unlock()
		return
	}
	c.mu.Unlock()
	var err error
	if c.sleepState.sleep != nil {
		err = c.sleepState.sleep(desired)
	}
	c.mu.Lock()
	before, beforeError := c.sleepState.sleepHeld, c.sleepState.sleepError
	if err != nil {
		c.sleepState.sleepError = err.Error()
	} else {
		c.sleepState.sleepHeld = desired
		c.sleepState.sleepError = ""
	}
	c.sleepState.sleepMu.Unlock()
	if c.sleepState.sleepHeld != before || c.sleepState.sleepError != beforeError {
		c.signalDomains(SnapshotDomains{Jobs: true})
	}
}

func (c *Core) checkSleep() {
	if !c.sleepState.sleepHeld || c.sleepState.sleep == nil {
		return
	}
	c.mu.Unlock()
	c.sleepState.sleepMu.Lock()
	c.mu.Lock()
	if !c.sleepState.sleepHeld || !c.sleepState.sleepWanted {
		c.sleepState.sleepMu.Unlock()
		return
	}
	c.mu.Unlock()
	err := c.sleepState.sleep(true)
	c.mu.Lock()
	if err != nil {
		c.sleepState.sleepHeld = false
		c.sleepState.sleepError = err.Error()
		c.signal()
	}
	c.sleepState.sleepMu.Unlock()
}

func (c *Core) maintenance() {
	defer c.workers.Done()
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	prune := time.NewTicker(time.Hour)
	defer prune.Stop()
	for {
		select {
		case <-c.ctx.Done():
			return
		case <-ticker.C:
			c.expireWorkspaceRequests(time.Now())
			c.expireApprovalGrants()
			c.pruneExpiredPrivacyMappings()
			c.mu.Lock()
			deadSFTPEvents := c.failDisconnectedConnectionsLocked()
			deadSFTPNotifications := c.sftpState.NotificationsLocked(deadSFTPEvents)
			c.expireConnectRequestsLocked(time.Now())
			c.expireTerminalRequestsLocked(time.Now())
			c.expireConnectionTestsLocked()
			c.expire(time.Now())
			c.schedule()
			c.checkSleep()
			c.mu.Unlock()
			deadSFTPNotifications.Emit()
		case <-prune.C:
			e := c.db.Prune()
			c.mu.Lock()
			if e != nil {
				c.pruneError = e.Error()
			} else {
				c.pruneError = ""
			}
			c.signal()
			c.mu.Unlock()
		}
	}
}

// BeginRequest pins storage for an entire IPC or desktop call, including its
// post-dispatch audit. No new request can race Wait after the admission fence.
func (c *Core) BeginRequest() (func(), bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return nil, false
	}
	c.workers.Add(1)
	return c.workers.Done, true
}

// ErrShutdownTimeout means workers may still own storage. Only process exit
// may release the instance lock in this case.
var ErrShutdownTimeout = errors.New("活动 SSH 任务未能及时退出，已保存状态将在下次启动标为未知")

func (c *Core) Close() error {
	c.closeOnce.Do(func() { c.closeErr = c.shutdown() })
	return c.closeErr
}

func (c *Core) shutdown() error {
	c.mu.Lock()
	c.closed = true
	c.invalidateTerminalRequestsLocked("", "", "应用正在退出，原接管请求已取消")
	c.cancelConnectionTestsLocked()
	sftpAbortEvents := c.sftpState.AbortAllLocked()
	sftpAbortNotifications := c.sftpState.NotificationsLocked(sftpAbortEvents)
	c.signal()
	c.cancel()
	c.mu.Unlock()
	sftpAbortNotifications.Emit()
	// Include job expiration writes in the shutdown deadline. Wait starts only
	// after those writes have registered any dependent cleanup workers.
	done := make(chan error, 1)
	go func() {
		c.mu.Lock()
		err := c.stopJobsOnExit()
		c.mu.Unlock()
		c.closePrivacyModel()
		c.workers.Wait()
		c.mu.Lock()
		auditErr := c.jobState.auditErr
		c.mu.Unlock()
		done <- errors.Join(err, auditErr)
	}()
	var jobErr error
	select {
	case jobErr = <-done:
	case <-time.After(12 * time.Second):
		c.mu.Lock()
		remotes := c.connectionState.remotesLocked("")
		c.mu.Unlock()
		for _, remote := range remotes {
			remote.Close()
		}
		select {
		case jobErr = <-done:
		case <-time.After(5 * time.Second):
			return ErrShutdownTimeout
		}
	}
	c.mu.Lock()
	remotes := c.connectionState.cancelLocked()
	c.updateSleep(false)
	c.mu.Unlock()
	for _, remote := range remotes {
		remote.Close()
	}
	return errors.Join(jobErr, c.finishPrivacyStats(), c.db.FlushOutput())
}

// ActiveCount includes approvals, queued work and open terminals so quitting
// never silently discards resources the user is still using.
func (c *Core) ActiveCount() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.jobState.activeCountLocked() + c.terminalState.activeCountLocked() + c.sftpState.ActiveCountLocked()
}
