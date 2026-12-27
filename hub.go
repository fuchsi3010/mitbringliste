package main

import "sync"

type sseClient struct {
	slug string
	ip   string
}

// Hub broadcasts lightweight update notifications to connected SSE clients
// scoped per party slug (with BroadcastAll for global restores) and enforces
// a per-IP connection limit.
type Hub struct {
	mu       sync.Mutex
	clients  map[chan struct{}]sseClient
	perIP    map[string]int
	maxPerIP int
	onChange func(count int)
}

func NewHub(maxPerIP int, onChange func(count int)) *Hub {
	if maxPerIP < 1 {
		maxPerIP = 20
	}
	return &Hub{
		clients:  make(map[chan struct{}]sseClient),
		perIP:    make(map[string]int),
		maxPerIP: maxPerIP,
		onChange: onChange,
	}
}

func (h *Hub) Subscribe(slug, ip string) (chan struct{}, bool) {
	h.mu.Lock()
	if h.perIP[ip] >= h.maxPerIP {
		h.mu.Unlock()
		return nil, false
	}
	ch := make(chan struct{}, 1)
	h.clients[ch] = sseClient{slug: slug, ip: ip}
	h.perIP[ip]++
	n := len(h.clients)
	h.mu.Unlock()

	if h.onChange != nil {
		h.onChange(n)
	}
	return ch, true
}

func (h *Hub) Unsubscribe(ch chan struct{}) {
	h.mu.Lock()
	if c, ok := h.clients[ch]; ok {
		delete(h.clients, ch)
		if h.perIP[c.ip] <= 1 {
			delete(h.perIP, c.ip)
		} else {
			h.perIP[c.ip]--
		}
	}
	n := len(h.clients)
	h.mu.Unlock()

	if h.onChange != nil {
		h.onChange(n)
	}
}

func (h *Hub) Count() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.clients)
}

func (h *Hub) Broadcast(slug string) {
	h.mu.Lock()
	for ch, c := range h.clients {
		if slug == "" || c.slug == slug {
			select {
			case ch <- struct{}{}:
			default:
			}
		}
	}
	h.mu.Unlock()
}

func (h *Hub) BroadcastAll() {
	h.Broadcast("")
}
