package unlockagent

import (
	"bytes"
	"errors"
	"net"
	"sync"
	"time"
)

type entry struct {
	value   []byte
	expires time.Time
}

type cache struct {
	mu       sync.Mutex
	entries  map[cacheKey]entry
	changed  chan struct{}
	grace    time.Duration
	emptyAt  time.Time
	stopping bool
}

func newCache(grace time.Duration) *cache {
	return &cache{
		entries: make(map[cacheKey]entry), changed: make(chan struct{}, 1),
		grace: grace, emptyAt: time.Now(),
	}
}

func (c *cache) signal() {
	select {
	case c.changed <- struct{}{}:
	default:
	}
}

// purge deletes expired values and records when the last entry expired, not
// when the scheduler happened to notice. The caller holds c.mu.
func (c *cache) purge(now time.Time) {
	var last time.Time
	for key, e := range c.entries {
		if !now.Before(e.expires) {
			clear(e.value)
			delete(c.entries, key)
			if e.expires.After(last) {
				last = e.expires
			}
		}
	}
	if len(c.entries) == 0 && !last.IsZero() {
		c.emptyAt = last
	}
}

// apply takes ownership of payload only on a successful store. A lookup result
// is independent of the cache, so expiry/removal can clear the cached slice.
func (c *cache) apply(op byte, key cacheKey, payload []byte, ttl time.Duration) ([]byte, byte) {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := time.Now()
	c.purge(now)
	if c.stopping {
		return nil, statusClosing
	}
	switch op {
	case opLookup:
		if e, ok := c.entries[key]; ok {
			return bytes.Clone(e.value), statusOK
		}
		return nil, statusMiss
	case opStore, opStoreTTL:
		if ttl <= 0 {
			return nil, statusBad
		}
		if e, ok := c.entries[key]; ok {
			clear(e.value)
		} else if len(c.entries) == maxEntries {
			oldestKey, oldest := c.earliest()
			clear(oldest.value)
			delete(c.entries, oldestKey)
		}
		c.entries[key] = entry{payload, now.Add(ttl)}
		c.emptyAt = time.Time{}
		c.signal()
		return nil, statusOK
	case opInvalidate:
		if e, ok := c.entries[key]; ok {
			clear(e.value)
			delete(c.entries, key)
			if len(c.entries) == 0 {
				c.emptyAt = now
			}
			c.signal()
		}
		return nil, statusOK
	default:
		return nil, statusBad
	}
}

// earliest must be called with c.mu held and at least one entry present.
func (c *cache) earliest() (cacheKey, entry) {
	var key cacheKey
	var oldest entry
	for k, e := range c.entries {
		if oldest.expires.IsZero() || e.expires.Before(oldest.expires) {
			key, oldest = k, e
		}
	}
	return key, oldest
}

func (c *cache) next() (deadline time.Time, stop bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := time.Now()
	c.purge(now)
	if len(c.entries) != 0 {
		_, e := c.earliest()
		return e.expires, false
	}
	deadline = c.emptyAt.Add(c.grace)
	c.stopping = !now.Before(deadline)
	return deadline, c.stopping
}

func (c *cache) destroy() {
	c.mu.Lock()
	defer c.mu.Unlock()
	for key, e := range c.entries {
		clear(e.value)
		delete(c.entries, key)
	}
}

func serve(listener net.Listener, grace time.Duration) error {
	c := newCache(grace)
	defer c.destroy()
	slots := make(chan struct{}, maxWorkers)
	acceptDone := make(chan error, 1)
	var workers sync.WaitGroup
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				acceptDone <- err
				return
			}
			select {
			case slots <- struct{}{}:
				workers.Add(1)
				go func() {
					defer workers.Done()
					defer func() { <-slots }()
					defer func() { _ = conn.Close() }()
					if conn.SetDeadline(time.Now().Add(serverTimeout)) == nil && verifyClient(conn) == nil {
						handle(conn, c)
					}
				}()
			default:
				_ = conn.Close()
			}
		}
	}()

	timer := time.NewTimer(time.Hour)
	defer timer.Stop()
	for {
		deadline, stop := c.next()
		if stop {
			_ = listener.Close()
			<-acceptDone // all worker Add calls have happened
			workers.Wait()
			return nil
		}
		timer.Reset(time.Until(deadline))
		select {
		case err := <-acceptDone:
			_ = listener.Close()
			workers.Wait()
			if errors.Is(err, net.ErrClosed) {
				return nil
			}
			return err
		case <-timer.C:
		case <-c.changed:
		}
	}
}
