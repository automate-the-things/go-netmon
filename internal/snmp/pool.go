package snmp

import (
	"fmt"
	"sync"
	"time"

	"github.com/jeremyhahn/go-netmon/internal/config"
)

// Pool manages a pool of SNMP clients
type Pool struct {
	clients map[string]*Client
	timeout time.Duration
	retries int
	mu      sync.RWMutex
}

// NewPool creates a new SNMP client pool
func NewPool(timeout time.Duration, retries int) *Pool {
	return &Pool{
		clients: make(map[string]*Client),
		timeout: timeout,
		retries: retries,
	}
}

// GetOrCreateWithCredentials returns the pooled client of a device, or creates
// and connects one. The caller has sealed the device's credentials and keeps
// them: the pooled client borrows creds, and the caller destroys them once the
// device is removed from the pool.
func (p *Pool) GetOrCreateWithCredentials(device *config.Device, creds *Credentials) (*Client, error) {
	if device == nil {
		return nil, ErrNilDevice
	}

	// Try to get existing client
	p.mu.RLock()
	client, exists := p.clients[device.Name]
	p.mu.RUnlock()

	if exists && client.IsConnected() {
		return client, nil
	}

	// Create new client with write lock
	p.mu.Lock()
	defer p.mu.Unlock()

	// Double-check after acquiring write lock
	if client, exists := p.clients[device.Name]; exists && client.IsConnected() {
		return client, nil
	}

	// Create new client
	created, err := NewClientWithCredentials(device, creds, p.timeout, p.retries)
	if err != nil {
		return nil, fmt.Errorf("failed to create SNMP client: %w", err)
	}

	// Connect to device
	if err := created.Connect(); err != nil {
		return nil, fmt.Errorf("failed to connect to device: %w", err)
	}

	// Store in pool
	p.clients[device.Name] = created

	return created, nil
}

// Remove removes a client from the pool and closes its connection
func (p *Pool) Remove(deviceName string) error {
	p.mu.Lock()
	defer p.mu.Unlock()

	client, exists := p.clients[deviceName]
	if !exists {
		return nil
	}

	// Drop the client whether or not Close succeeds; a closed client still reports connected.
	delete(p.clients, deviceName)

	if err := client.Close(); err != nil {
		return fmt.Errorf("failed to close client connection: %w", err)
	}

	return nil
}

// CloseAll closes all clients in the pool
func (p *Pool) CloseAll() error {
	p.mu.Lock()
	defer p.mu.Unlock()

	var lastErr error
	for name, client := range p.clients {
		if err := client.Close(); err != nil {
			lastErr = fmt.Errorf("failed to close client %s: %w", name, err)
		}
	}

	// Clear the map
	p.clients = make(map[string]*Client)

	return lastErr
}

// Size returns the number of clients in the pool
func (p *Pool) Size() int {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return len(p.clients)
}

// HealthCheck performs a health check on all clients
func (p *Pool) HealthCheck() map[string]error {
	p.mu.RLock()
	clients := make(map[string]*Client, len(p.clients))
	for name, client := range p.clients {
		clients[name] = client
	}
	p.mu.RUnlock()

	results := make(map[string]error)
	var mu sync.Mutex
	var wg sync.WaitGroup

	for name, client := range clients {
		wg.Add(1)
		go func(n string, c *Client) {
			defer wg.Done()

			// Try to get device info as a health check
			_, err := c.GetDeviceInfo()

			mu.Lock()
			results[n] = err
			mu.Unlock()
		}(name, client)
	}

	wg.Wait()
	return results
}
