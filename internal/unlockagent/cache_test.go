package unlockagent

import (
	"bytes"
	"testing"
	"time"
)

func TestFixedExpiryAndRefresh(t *testing.T) {
	c := newCache(time.Hour, time.Second)
	key := cacheKey{1}
	first := []byte{1, 2, 3}
	if _, status := c.apply(opStore, key, first); status != statusOK {
		t.Fatal("store refused")
	}
	expiry := c.entries[key].expires
	value, status := c.apply(opLookup, key, nil)
	if status != statusOK || !bytes.Equal(value, first) || c.entries[key].expires != expiry {
		t.Fatal("lookup did not return the value at its original fixed expiry")
	}
	clear(value)
	if first[0] == 0 {
		t.Fatal("lookup returned a mutable alias")
	}
	c.entries[key] = entry{first, time.Now().Add(-time.Nanosecond)}
	if _, status := c.apply(opLookup, key, nil); status != statusMiss || !bytes.Equal(first, []byte{0, 0, 0}) {
		t.Fatal("expired entry was reused or not cleared")
	}

	second := []byte{4}
	third := []byte{5}
	c.apply(opStore, key, second)
	c.apply(opStore, key, third)
	if second[0] != 0 || !c.entries[key].expires.After(time.Now()) {
		t.Fatal("refresh did not wipe the old value and set a new expiry")
	}
	c.apply(opInvalidate, key, nil)
	if _, status := c.apply(opLookup, key, nil); status != statusMiss || third[0] != 0 {
		t.Fatal("invalid entry was reused or not cleared")
	}
}

func TestCacheCapacityAndDestroy(t *testing.T) {
	c := newCache(time.Hour, time.Second)
	first := []byte{1}
	c.apply(opStore, cacheKey{}, first)
	c.entries[cacheKey{}] = entry{first, time.Now().Add(time.Minute)}
	for i := 1; i <= maxEntries; i++ {
		c.apply(opStore, cacheKey{byte(i)}, []byte{byte(i)})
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
