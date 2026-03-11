package process

import (
	"fmt"
	"log"
	"sync"
	"time"
)

// Manager manages Claude processes
type Manager struct {
	processes      map[string]*HeadlessProcess
	mu             sync.RWMutex
	graceTimer     *time.Timer
	graceSessionID string
}

// NewManager creates a new process manager
func NewManager() *Manager {
	return &Manager{
		processes: make(map[string]*HeadlessProcess),
	}
}

// Spawn spawns a new headless Claude process for a session.
// Enforces singleton behavior: only one process can exist at a time.
// If a process exists for a different session, it is killed first.
func (m *Manager) Spawn(sessionID, cwd, claudeSessionID string) (*HeadlessProcess, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	// Cancel any pending grace period since we're spawning
	m.cancelGracePeriodLocked()

	// Check if process already exists for this session
	if existing, ok := m.processes[sessionID]; ok {
		return existing, nil
	}

	// Singleton enforcement: kill any existing process for a different session
	for existingID, existingHP := range m.processes {
		log.Printf("[%s] Killing existing process for session %s to enforce singleton", sessionID, existingID)
		if err := existingHP.Kill(); err != nil {
			log.Printf("[%s] Error killing existing process: %v", existingID, err)
		}
		delete(m.processes, existingID)
	}

	// Create new process
	hp, err := NewHeadlessProcess(sessionID, cwd, claudeSessionID)
	if err != nil {
		return nil, err
	}

	m.processes[sessionID] = hp

	// Monitor process termination
	go func() {
		if err := hp.Wait(); err != nil {
			log.Printf("[%s] Claude process exited with error: %v", sessionID, err)
		} else {
			log.Printf("[%s] Claude process exited normally", sessionID)
		}

		// Clean up
		m.mu.Lock()
		delete(m.processes, sessionID)
		m.mu.Unlock()
	}()

	return hp, nil
}

// Get returns a process by session ID
func (m *Manager) Get(sessionID string) (*HeadlessProcess, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	if hp, ok := m.processes[sessionID]; ok {
		return hp, nil
	}

	return nil, fmt.Errorf("no process found for session %s", sessionID)
}

// Kill terminates a process
func (m *Manager) Kill(sessionID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if hp, ok := m.processes[sessionID]; ok {
		if err := hp.Kill(); err != nil {
			return err
		}
		delete(m.processes, sessionID)
		return nil
	}

	return fmt.Errorf("no process found for session %s", sessionID)
}

// SendMessage sends a message to a session's Claude process
func (m *Manager) SendMessage(sessionID string, content interface{}) error {
	hp, err := m.Get(sessionID)
	if err != nil {
		return err
	}

	return hp.SendMessage(content)
}

// StartGracePeriod starts a 10-second timer to kill the process for the given session.
// If no client reconnects within the grace period, the process is killed.
func (m *Manager) StartGracePeriod(sessionID string) {
	m.mu.Lock()
	defer m.mu.Unlock()

	// Cancel any existing grace timer
	m.cancelGracePeriodLocked()

	log.Printf("[%s] Starting 10s grace period before killing process", sessionID)
	m.graceSessionID = sessionID
	m.graceTimer = time.AfterFunc(10*time.Second, func() {
		m.mu.Lock()
		defer m.mu.Unlock()

		// Only kill if the grace period hasn't been cancelled
		if m.graceSessionID == sessionID {
			if hp, ok := m.processes[sessionID]; ok {
				log.Printf("[%s] Grace period expired, killing process", sessionID)
				if err := hp.Kill(); err != nil {
					log.Printf("[%s] Error killing process after grace period: %v", sessionID, err)
				}
				delete(m.processes, sessionID)
			}
			m.graceSessionID = ""
			m.graceTimer = nil
		}
	})
}

// CancelGracePeriod cancels any active grace period timer.
func (m *Manager) CancelGracePeriod() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.cancelGracePeriodLocked()
}

// cancelGracePeriodLocked cancels the grace timer (caller must hold the lock).
func (m *Manager) cancelGracePeriodLocked() {
	if m.graceTimer != nil {
		log.Printf("[%s] Grace period cancelled", m.graceSessionID)
		m.graceTimer.Stop()
		m.graceTimer = nil
		m.graceSessionID = ""
	}
}

// GetActiveSessionID returns the session ID of the currently active process, or "" if none.
func (m *Manager) GetActiveSessionID() string {
	m.mu.RLock()
	defer m.mu.RUnlock()

	for sessionID := range m.processes {
		return sessionID
	}
	return ""
}

// GetActiveGeneratingCount returns the number of processes currently generating
func (m *Manager) GetActiveGeneratingCount() int {
	m.mu.RLock()
	defer m.mu.RUnlock()

	count := 0
	for _, hp := range m.processes {
		if hp.IsGenerating {
			count++
		}
	}
	return count
}

// GetProcessCount returns the total number of processes
func (m *Manager) GetProcessCount() int {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return len(m.processes)
}
