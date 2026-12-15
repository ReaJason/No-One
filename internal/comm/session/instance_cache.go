package session

import (
	"container/list"
	"encoding/hex"
	"sync"
	"time"

	"noone/internal/comm/envelope"
)

const MaxTrackedInstancesPerSite = 32

type InstanceState struct {
	EndpointID     [envelope.EndpointIDSize]byte
	BootInstanceID string
	StagedPlugins  map[string]string // plugin_id -> version
	StreamStaged   bool
	LastSeen       time.Time
}

// InstanceCache is a per-site capacity-32 LRU table tracking Worker sub-instances
// keyed by 16-byte EndpointID (12B SiteBaseID + 4B WorkerSubID).
type InstanceCache struct {
	mu       sync.Mutex
	capacity int
	order    *list.List
	entries  map[[envelope.EndpointIDSize]byte]*list.Element
}

func NewInstanceCache(capacity int) *InstanceCache {
	if capacity <= 0 {
		capacity = MaxTrackedInstancesPerSite
	}
	return &InstanceCache{
		capacity: capacity,
		order:    list.New(),
		entries:  make(map[[envelope.EndpointIDSize]byte]*list.Element, capacity),
	}
}

// Observe records a response from epID with bootInstanceID.
// If bootInstanceID changed, all StagedPlugins for this worker are immediately cleared
// and restarted returns true.
func (c *InstanceCache) Observe(epID [envelope.EndpointIDSize]byte, bootInstanceID string, now time.Time) (restarted bool) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if elem, ok := c.entries[epID]; ok {
		st := elem.Value.(*InstanceState)
		c.order.MoveToFront(elem)
		st.LastSeen = now
		if bootInstanceID != "" && st.BootInstanceID != "" && st.BootInstanceID != bootInstanceID {
			st.BootInstanceID = bootInstanceID
			st.StagedPlugins = make(map[string]string)
			st.StreamStaged = false
			return true
		}
		if bootInstanceID != "" {
			st.BootInstanceID = bootInstanceID
		}
		return false
	}

	if c.order.Len() >= c.capacity {
		oldest := c.order.Back()
		if oldest != nil {
			oldState := oldest.Value.(*InstanceState)
			delete(c.entries, oldState.EndpointID)
			c.order.Remove(oldest)
		}
	}
	st := &InstanceState{
		EndpointID:     epID,
		BootInstanceID: bootInstanceID,
		StagedPlugins:  make(map[string]string),
		LastSeen:       now,
	}
	elem := c.order.PushFront(st)
	c.entries[epID] = elem
	return false
}

func (c *InstanceCache) BootInstanceID(epID [envelope.EndpointIDSize]byte) string {
	c.mu.Lock()
	defer c.mu.Unlock()
	if element, ok := c.entries[epID]; ok {
		return element.Value.(*InstanceState).BootInstanceID
	}
	return ""
}

func (c *InstanceCache) IsPluginStaged(epID [envelope.EndpointIDSize]byte, pluginID, version string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	elem, ok := c.entries[epID]
	if !ok {
		return false
	}
	st := elem.Value.(*InstanceState)
	return st.StagedPlugins[pluginID] == version
}

func (c *InstanceCache) MarkPluginStaged(epID [envelope.EndpointIDSize]byte, pluginID, version string, now time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	elem, ok := c.entries[epID]
	if !ok {
		if c.order.Len() >= c.capacity {
			if oldest := c.order.Back(); oldest != nil {
				delete(c.entries, oldest.Value.(*InstanceState).EndpointID)
				c.order.Remove(oldest)
			}
		}
		st := &InstanceState{
			EndpointID:    epID,
			StagedPlugins: map[string]string{pluginID: version},
			LastSeen:      now,
		}
		c.entries[epID] = c.order.PushFront(st)
		return
	}
	st := elem.Value.(*InstanceState)
	c.order.MoveToFront(elem)
	st.StagedPlugins[pluginID] = version
	st.LastSeen = now
}

func (c *InstanceCache) ClearPlugin(epID [envelope.EndpointIDSize]byte, pluginID string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if elem, ok := c.entries[epID]; ok {
		delete(elem.Value.(*InstanceState).StagedPlugins, pluginID)
	}
}

func (c *InstanceCache) IsStreamStaged(epID [envelope.EndpointIDSize]byte) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	elem, ok := c.entries[epID]
	if !ok {
		return false
	}
	return elem.Value.(*InstanceState).StreamStaged
}

func (c *InstanceCache) SetStreamStaged(epID [envelope.EndpointIDSize]byte, staged bool, now time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	elem, ok := c.entries[epID]
	if !ok {
		if !staged {
			return
		}
		if c.order.Len() >= c.capacity {
			if oldest := c.order.Back(); oldest != nil {
				delete(c.entries, oldest.Value.(*InstanceState).EndpointID)
				c.order.Remove(oldest)
			}
		}
		st := &InstanceState{
			EndpointID:    epID,
			StagedPlugins: make(map[string]string),
			StreamStaged:  true,
			LastSeen:      now,
		}
		c.entries[epID] = c.order.PushFront(st)
		return
	}
	st := elem.Value.(*InstanceState)
	c.order.MoveToFront(elem)
	st.StreamStaged = staged
	st.LastSeen = now
}

func (c *InstanceCache) ResetAll() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.order.Init()
	c.entries = make(map[[envelope.EndpointIDSize]byte]*list.Element, c.capacity)
}

func (c *InstanceCache) ResetBootstrap(epID [envelope.EndpointIDSize]byte, stubBootID [8]byte, now time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if element, ok := c.entries[epID]; ok {
		state := element.Value.(*InstanceState)
		state.StagedPlugins = make(map[string]string)
		state.StreamStaged = false
		state.LastSeen = now
		return
	}
	if c.order.Len() >= c.capacity {
		oldest := c.order.Back()
		if oldest != nil {
			delete(c.entries, oldest.Value.(*InstanceState).EndpointID)
			c.order.Remove(oldest)
		}
	}
	state := &InstanceState{EndpointID: epID, BootInstanceID: "stub:" + hex.EncodeToString(stubBootID[:]), StagedPlugins: make(map[string]string), LastSeen: now}
	c.entries[epID] = c.order.PushFront(state)
}

func (c *InstanceCache) Len() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.order.Len()
}
