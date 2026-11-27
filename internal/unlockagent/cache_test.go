package unlockagent

import (
	"bytes"
	"testing"
	"time"
)

func TestFixedExpiryAndRefresh(t *testing.T) {
	c := newCache(time.Second)
	key := cacheKey{1}
	first := []byte{1, 2, 3}
	if _, status := c.apply(opStore, key, first, time.Hour); status != statusOK {
		t.Fatal("store refused")
	}
	expiry := c.entries[key].expires
	value, status := c.apply(opLookup, key, nil, 0)
	if status != statusOK || !bytes.Equal(value, first) || c.entries[key].expires != expiry {
		t.Fatal("lookup did not return the value at its original fixed expiry")
	}
	clear(value)
	if first[0] == 0 {
		t.Fatal("lookup returned a mutable alias")
	}
	c.entries[key] = entry{first, time.Now().Add(-time.Nanosecond)}
	if _, status := c.apply(opLookup, key, nil, 0); status != statusMiss || !bytes.Equal(first, []byte{0, 0, 0}) {
		t.Fatal("expired entry was reused or not cleared")
	}

	second := []byte{4}
	third := []byte{5}
	c.apply(opStore, key, second, time.Hour)
	c.apply(opStore, key, third, time.Hour)
	if second[0] != 0 || !c.entries[key].expires.After(time.Now()) {
		t.Fatal("refresh did not wipe the old value and set a new expiry")
	}
	c.apply(opInvalidate, key, nil, 0)
	if _, status := c.apply(opLookup, key, nil, 0); status != statusMiss || third[0] != 0 {
		t.Fatal("invalid entry was reused or not cleared")
	}
}

func TestCacheCapacityAndDestroy(t *testing.T) {
	c := newCache(time.Second)
	first := []byte{1}
	c.apply(opStore, cacheKey{}, first, time.Hour)
	c.entries[cacheKey{}] = entry{first, time.Now().Add(time.Minute)}
	for i := 1; i <= maxEntries; i++ {
		c.apply(opStore, cacheKey{byte(i)}, []byte{byte(i)}, time.Hour)
	}
	if _, ok := c.entries[cacheKey{}]; ok || len(c.entries) != maxEntries || first[0] != 0 {
		t.Fatal("cache did not evict and clear the earliest entry")
	}
	v := c.entries[cacheKey{1}].value
	c.destroy()
	if len(c.entries) != 0 || v[0] != 0 {
		t.Fatal("cache shutdown did not clear the entries")
	}
}

func TestEntryTTLDoesNotAffectOtherEntries(t *testing.T) {
	c := newCache(time.Second)
	short, long := cacheKey{1}, cacheKey{2}
	before := time.Now()
	c.apply(opStoreTTL, short, []byte{1}, time.Minute)
	c.apply(opStoreTTL, long, []byte{2}, time.Hour)
	after := time.Now()
	for key, ttl := range map[cacheKey]time.Duration{short: time.Minute, long: time.Hour} {
		expiry := c.entries[key].expires
		if expiry.Before(before.Add(ttl)) || expiry.After(after.Add(ttl)) {
			t.Fatalf("key %d did not use its own TTL", key[0])
		}
	}
	original := c.entries[long].expires
	c.apply(opStoreTTL, short, []byte{3}, 5*time.Minute)
	if expiry := c.entries[short].expires; expiry.Before(before.Add(5*time.Minute)) || c.entries[long].expires != original {
		t.Fatal("refresh used the wrong TTL or changed an unrelated entry")
	}
	c.apply(opInvalidate, short, nil, 0)
	if got, status := c.apply(opLookup, long, nil, 0); status != statusOK || !bytes.Equal(got, []byte{2}) {
		t.Fatal("invalidating one entry affected another")
	}
}
