package session

import (
	"encoding/hex"
	"strings"
	"sync"
	"time"

	"noone/internal/comm/envelope"
)

const MaxTrackedInstancesPerSite = 32

type StagedPlugin struct {
	Version   string
	SHA256Hex string
}

type InstanceState struct {
	EndpointID     [envelope.EndpointIDSize]byte
	BootInstanceID string
	StagedPlugins  map[string]StagedPlugin // plugin_id -> staged version and verified sha256 hex
	StreamStaged   bool
	LastSeen       time.Time
}

type instanceNode struct {
	state *InstanceState
	prev  *instanceNode
	next  *instanceNode
}

// InstanceCache is a per-site capacity-32 LRU table tracking Worker sub-instances
// keyed by 16-byte EndpointID (12B SiteBaseID + 4B WorkerSubID).
type InstanceCache struct {
	mu       sync.Mutex
	capacity int
	head     *instanceNode
	tail     *instanceNode
	entries  map[[envelope.EndpointIDSize]byte]*instanceNode
}

func NewInstanceCache(capacity int) *InstanceCache {
	if capacity <= 0 {
		capacity = MaxTrackedInstancesPerSite
	}
	return &InstanceCache{
		capacity: capacity,
		entries:  make(map[[envelope.EndpointIDSize]byte]*instanceNode, capacity),
	}
}

func (c *InstanceCache) moveToFrontLocked(node *instanceNode) {
	if c.head == node {
		return
	}
	if node.prev != nil {
		node.prev.next = node.next
	}
	if node.next != nil {
		node.next.prev = node.prev
	}
	if c.tail == node {
		c.tail = node.prev
	}
	node.prev = nil
	node.next = c.head
	if c.head != nil {
		c.head.prev = node
	}
	c.head = node
	if c.tail == nil {
		c.tail = node
	}
}

func (c *InstanceCache) pushFrontLocked(st *InstanceState) {
	if len(c.entries) >= c.capacity && c.tail != nil {
		oldest := c.tail
		delete(c.entries, oldest.state.EndpointID)
		c.tail = oldest.prev
		if c.tail != nil {
			c.tail.next = nil
		} else {
			c.head = nil
		}
		oldest.prev = nil
		oldest.next = nil
	}
	node := &instanceNode{state: st, next: c.head}
	if c.head != nil {
		c.head.prev = node
	}
	c.head = node
	if c.tail == nil {
		c.tail = node
	}
	c.entries[st.EndpointID] = node
}

// Observe records a response from epID with bootInstanceID.
// If bootInstanceID changed, all StagedPlugins for this worker are immediately cleared
// and restarted returns true.
func (c *InstanceCache) Observe(epID [envelope.EndpointIDSize]byte, bootInstanceID string, now time.Time) (restarted bool) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if node, ok := c.entries[epID]; ok {
		st := node.state
		c.moveToFrontLocked(node)
		st.LastSeen = now
		if bootInstanceID != "" && st.BootInstanceID != "" && st.BootInstanceID != bootInstanceID {
			st.BootInstanceID = bootInstanceID
			st.StagedPlugins = make(map[string]StagedPlugin)
			st.StreamStaged = false
			return true
		}
		if bootInstanceID != "" {
			st.BootInstanceID = bootInstanceID
		}
		return false
	}

	c.pushFrontLocked(&InstanceState{
		EndpointID:     epID,
		BootInstanceID: bootInstanceID,
		StagedPlugins:  make(map[string]StagedPlugin),
		LastSeen:       now,
	})
	return false
}

func (c *InstanceCache) BootInstanceID(epID [envelope.EndpointIDSize]byte) string {
	c.mu.Lock()
	defer c.mu.Unlock()
	if node, ok := c.entries[epID]; ok {
		return node.state.BootInstanceID
	}
	return ""
}

func (c *InstanceCache) IsPluginStaged(epID [envelope.EndpointIDSize]byte, pluginID, version string, sha256 []byte) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	node, ok := c.entries[epID]
	if !ok {
		return false
	}
	st, ok := node.state.StagedPlugins[pluginID]
	if !ok || st.Version != version {
		return false
	}
	if len(sha256) > 0 {
		return st.SHA256Hex != "" && strings.EqualFold(st.SHA256Hex, hex.EncodeToString(sha256))
	}
	return true
}

func (c *InstanceCache) HasRemotePlugin(epID [envelope.EndpointIDSize]byte, pluginID string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	node, ok := c.entries[epID]
	if !ok {
		return false
	}
	_, exists := node.state.StagedPlugins[pluginID]
	return exists
}

func (c *InstanceCache) MarkPluginStaged(epID [envelope.EndpointIDSize]byte, pluginID, version string, sha256 []byte, now time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	entry := StagedPlugin{
		Version:   version,
		SHA256Hex: hex.EncodeToString(sha256),
	}
	node, ok := c.entries[epID]
	if !ok {
		c.pushFrontLocked(&InstanceState{
			EndpointID:    epID,
			StagedPlugins: map[string]StagedPlugin{pluginID: entry},
			LastSeen:      now,
		})
		return
	}
	c.moveToFrontLocked(node)
	node.state.StagedPlugins[pluginID] = entry
	node.state.LastSeen = now
}

// ObserveRemotePlugin records a plugin_id@version reported by handshake without
// treating its digest as verified, preserving any digest already verified in this session.
func (c *InstanceCache) ObserveRemotePlugin(epID [envelope.EndpointIDSize]byte, pluginID, version string, now time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	node, ok := c.entries[epID]
	if !ok {
		c.pushFrontLocked(&InstanceState{
			EndpointID:    epID,
			StagedPlugins: map[string]StagedPlugin{pluginID: {Version: version}},
			LastSeen:      now,
		})
		return
	}
	c.moveToFrontLocked(node)
	if existing, exists := node.state.StagedPlugins[pluginID]; exists && existing.Version == version && existing.SHA256Hex != "" {
		node.state.LastSeen = now
		return
	}
	node.state.StagedPlugins[pluginID] = StagedPlugin{Version: version}
	node.state.LastSeen = now
}

func (c *InstanceCache) ClearPlugin(epID [envelope.EndpointIDSize]byte, pluginID string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if node, ok := c.entries[epID]; ok {
		delete(node.state.StagedPlugins, pluginID)
	}
}

func (c *InstanceCache) IsStreamStaged(epID [envelope.EndpointIDSize]byte) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	node, ok := c.entries[epID]
	if !ok {
		return false
	}
	return node.state.StreamStaged
}

func (c *InstanceCache) SetStreamStaged(epID [envelope.EndpointIDSize]byte, staged bool, now time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	node, ok := c.entries[epID]
	if !ok {
		if !staged {
			return
		}
		c.pushFrontLocked(&InstanceState{
			EndpointID:    epID,
			StagedPlugins: make(map[string]StagedPlugin),
			StreamStaged:  true,
			LastSeen:      now,
		})
		return
	}
	c.moveToFrontLocked(node)
	node.state.StreamStaged = staged
	node.state.LastSeen = now
}

func (c *InstanceCache) ResetAll() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.head = nil
	c.tail = nil
	c.entries = make(map[[envelope.EndpointIDSize]byte]*instanceNode, c.capacity)
}

func (c *InstanceCache) ResetBootstrap(epID [envelope.EndpointIDSize]byte, stubBootID [8]byte, now time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if node, ok := c.entries[epID]; ok {
		node.state.StagedPlugins = make(map[string]StagedPlugin)
		node.state.StreamStaged = false
		node.state.LastSeen = now
		return
	}
	c.pushFrontLocked(&InstanceState{
		EndpointID:     epID,
		BootInstanceID: "stub:" + hex.EncodeToString(stubBootID[:]),
		StagedPlugins:  make(map[string]StagedPlugin),
		LastSeen:       now,
	})
}

func (c *InstanceCache) Len() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.entries)
}
