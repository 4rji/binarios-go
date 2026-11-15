package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/4rji/nuke-program/internal/vault"
	"github.com/wailsapp/wails/v3/pkg/application"
)

const defaultUnlockWindow = 10 * time.Second

type VaultEvent struct {
	VaultID  string  `json:"vaultId"`
	Status   string  `json:"status"`
	Message  string  `json:"message"`
	Attempts int     `json:"attempts"`
	Deadline int64   `json:"deadline"`
	Phase    string  `json:"phase"`
	Percent  float64 `json:"percent"`
}

type UnlockState struct {
	VaultID  string      `json:"vaultId"`
	Status   string      `json:"status"`
	Message  string      `json:"message"`
	Attempts int         `json:"attempts"`
	Deadline int64       `json:"deadline"`
	Mount    MountResult `json:"mount"`
}

type runtimeVault struct {
	path     string
	root     string
	name     string
	status   string
	attempts int
	deadline time.Time
	timer    *time.Timer
	session  *vault.Session
	mount    MountResult
}

type nukeJob struct {
	id            string
	reason        string
	containerPath string
	vaultRoot     string
	runtimeState  *runtimeVault
	session       *vault.Session
	mount         MountResult
}

type VaultService struct {
	mu                sync.Mutex
	nukeWG            sync.WaitGroup
	dataRoot          string
	vaultDir          string
	challengeDir      string
	runtime           map[string]*runtimeVault
	mounter           platformMounter
	emit              func(string, any)
	challengeDuration time.Duration
	kdfParams         vault.KDFParams
	quit              func()
}

func NewVaultService(dataRoot string) (*VaultService, error) {
	if dataRoot == "" {
		configRoot, err := os.UserConfigDir()
		if err != nil {
			return nil, err
		}
		dataRoot = filepath.Join(configRoot, "NukeVault")
	}
	dataRoot, err := filepath.Abs(dataRoot)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(dataRoot, 0o700); err != nil {
		return nil, err
	}
	if err := os.Chmod(dataRoot, 0o700); err != nil {
		return nil, err
	}
	vaultDir, err := loadVaultDirectory(dataRoot)
	if err != nil {
		return nil, err
	}
	challengeDir := filepath.Join(dataRoot, "challenges")
	if err := os.MkdirAll(vaultDir, 0o700); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(challengeDir, 0o700); err != nil {
		return nil, err
	}
	if err := os.Chmod(vaultDir, 0o700); err != nil {
		return nil, err
	}
	if err := os.Chmod(challengeDir, 0o700); err != nil {
		return nil, err
	}
	return &VaultService{
		dataRoot:          dataRoot,
		vaultDir:          vaultDir,
		challengeDir:      challengeDir,
		runtime:           make(map[string]*runtimeVault),
		mounter:           newPlatformMounter(),
		challengeDuration: defaultUnlockWindow,
		kdfParams:         vault.DefaultKDFParams,
		quit: func() {
			application.Get().Quit()
		},
	}, nil
}

func (s *VaultService) setEmitter(emit func(string, any)) {
	s.mu.Lock()
	s.emit = emit
	s.mu.Unlock()
}

func (s *VaultService) ListVaults() ([]vault.VaultInfo, error) {
	s.mu.Lock()
	vaultDir := s.vaultDir
	s.mu.Unlock()
	return vault.List(vaultDir)
}

func (s *VaultService) CreateVault(name, password, nukePassword string) (vault.VaultInfo, error) {
	s.mu.Lock()
	vaultDir := s.vaultDir
	s.mu.Unlock()
	return vault.Create(vaultDir, name, password, nukePassword, s.kdfParams)
}

func (s *VaultService) ArmVault(id string) (UnlockState, error) {
	s.mu.Lock()
	vaultRoot := s.vaultDir
	s.mu.Unlock()
	containerPath, err := vault.FindPath(vaultRoot, id)
	if err != nil {
		return UnlockState{}, err
	}
	info, err := vault.ReadInfo(containerPath)
	if err != nil {
		return UnlockState{}, err
	}
	s.mu.Lock()
	if existing := s.runtime[id]; existing != nil {
		state := stateFromRuntime(id, existing, "Challenge already active.")
		s.mu.Unlock()
		return state, nil
	}
	persisted, found, err := s.loadChallengeState(id)
	if err != nil {
		s.mu.Unlock()
		return UnlockState{}, fmt.Errorf("load persisted challenge: %w", err)
	}
	attempts := 0
	deadline := time.Now().Add(s.challengeDuration)
	message := "Challenge armed. Enter a password within 10 seconds."
	if found {
		attempts = persisted.Attempts
		deadline = time.UnixMilli(persisted.Deadline)
		message = fmt.Sprintf("Challenge resumed with %d of 3 failed attempts. Existing deadline preserved.", attempts)
	} else if err := s.saveChallengeState(id, attempts, deadline); err != nil {
		s.mu.Unlock()
		return UnlockState{}, fmt.Errorf("persist challenge: %w", err)
	}
	runtimeState := &runtimeVault{
		path:     containerPath,
		root:     vaultRoot,
		name:     info.Name,
		status:   "armed",
		attempts: attempts,
		deadline: deadline,
	}
	s.runtime[id] = runtimeState
	if attempts >= 3 || !deadline.After(time.Now()) {
		reason := "The persisted challenge deadline expired while NukeVault was closed."
		if attempts >= 3 {
			reason = "The persisted challenge already contains three incorrect attempts."
		}
		job := s.claimNukeLocked(id, reason)
		s.mu.Unlock()
		if job != nil {
			go s.runNuke(job)
		}
		return UnlockState{VaultID: id, Status: "nuking", Attempts: attempts, Message: reason + " Nuke started."}, nil
	}
	runtimeState.timer = s.newChallengeTimer(id, runtimeState.deadline)
	state := stateFromRuntime(id, runtimeState, message)
	s.mu.Unlock()
	s.emitEvent(VaultEvent{VaultID: id, Status: "armed", Message: state.Message, Attempts: attempts, Deadline: state.Deadline})
	return state, nil
}

func (s *VaultService) SubmitPassword(id, password string) (UnlockState, error) {
	s.mu.Lock()
	runtimeState := s.runtime[id]
	if runtimeState == nil || runtimeState.status != "armed" {
		s.mu.Unlock()
		return UnlockState{}, errors.New("vault challenge is not armed")
	}
	if runtimeState.timer != nil {
		runtimeState.timer.Stop()
	}
	runtimeState.status = "verifying"
	containerPath := runtimeState.path
	s.mu.Unlock()

	unlocked, err := vault.Authenticate(containerPath, password)
	password = ""
	if errors.Is(err, vault.ErrNukePassword) {
		if !s.queueNuke(id, "The dedicated Nuke password was entered.") {
			return UnlockState{}, errors.New("vault challenge ended")
		}
		return UnlockState{VaultID: id, Status: "nuking", Message: "Nuke password accepted. Key destruction started."}, nil
	}
	if errors.Is(err, vault.ErrWrongPassword) {
		s.mu.Lock()
		runtimeState = s.runtime[id]
		if runtimeState == nil || runtimeState.status != "verifying" {
			s.mu.Unlock()
			return UnlockState{}, errors.New("vault challenge ended")
		}
		runtimeState.attempts++
		attempts := runtimeState.attempts
		nextDeadline := time.Now().Add(s.challengeDuration)
		if attempts >= 3 {
			nextDeadline = time.Now()
		}
		if persistErr := s.saveChallengeState(id, attempts, nextDeadline); persistErr != nil {
			job := s.claimNukeLocked(id, "The failed-attempt counter could not be persisted safely.")
			s.mu.Unlock()
			if job != nil {
				go s.runNuke(job)
			}
			return UnlockState{VaultID: id, Status: "nuking", Attempts: attempts, Message: "Challenge persistence failed. Nuke started."}, nil
		}
		if attempts >= 3 {
			job := s.claimNukeLocked(id, "Three incorrect passwords were entered.")
			s.mu.Unlock()
			if job == nil {
				return UnlockState{}, errors.New("vault challenge ended")
			}
			go s.runNuke(job)
			return UnlockState{VaultID: id, Status: "nuking", Attempts: attempts, Message: "Third failure. Nuke started."}, nil
		}
		runtimeState.status = "armed"
		runtimeState.deadline = nextDeadline
		runtimeState.timer = s.newChallengeTimer(id, runtimeState.deadline)
		state := stateFromRuntime(id, runtimeState, fmt.Sprintf("Incorrect password. Attempt %d of 3.", attempts))
		s.mu.Unlock()
		s.emitEvent(VaultEvent{VaultID: id, Status: "armed", Message: state.Message, Attempts: attempts, Deadline: state.Deadline})
		return state, nil
	}
	if err != nil {
		s.mu.Lock()
		delete(s.runtime, id)
		s.mu.Unlock()
		return UnlockState{}, err
	}

	s.mu.Lock()
	runtimeState = s.runtime[id]
	if runtimeState == nil || runtimeState.status != "verifying" {
		s.mu.Unlock()
		clear(unlocked.MasterKey)
		return UnlockState{}, errors.New("vault challenge ended")
	}
	s.mu.Unlock()
	if err := s.clearChallengeState(id); err != nil {
		s.mu.Lock()
		delete(s.runtime, id)
		s.mu.Unlock()
		clear(unlocked.MasterKey)
		return UnlockState{}, fmt.Errorf("clear persisted challenge after successful authentication: %w", err)
	}

	session, err := vault.StartSession(containerPath, unlocked, func(sessionErr error) {
		s.emitEvent(VaultEvent{VaultID: id, Status: "error", Message: sessionErr.Error()})
	})
	// The session holds its own copies of the key and the file tree.
	unlocked.Zero()
	if err != nil {
		s.mu.Lock()
		delete(s.runtime, id)
		s.mu.Unlock()
		return UnlockState{}, err
	}

	mountCtx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	mount, mountErr := s.mounter.Mount(mountCtx, unlocked.Header.Name, session.URL(), s.dataRoot)
	cancel()
	if mount.URL == "" {
		mount.URL = session.URL()
	}
	message := mount.Message
	if mountErr != nil && message == "" {
		message = mountErr.Error()
	}
	s.mu.Lock()
	runtimeState = s.runtime[id]
	if runtimeState == nil {
		s.mu.Unlock()
		_ = session.Close()
		return UnlockState{}, errors.New("vault challenge ended")
	}
	runtimeState.status = "mounted"
	runtimeState.session = session
	runtimeState.mount = mount
	state := stateFromRuntime(id, runtimeState, message)
	s.mu.Unlock()
	s.emitEvent(VaultEvent{VaultID: id, Status: "mounted", Message: message})
	return state, nil
}

func (s *VaultService) newChallengeTimer(id string, deadline time.Time) *time.Timer {
	delay := time.Until(deadline)
	if delay < 0 {
		delay = 0
	}
	return time.AfterFunc(delay, func() {
		s.triggerNukeAtDeadline(id, deadline)
	})
}

func (s *VaultService) triggerNukeAtDeadline(id string, deadline time.Time) {
	s.mu.Lock()
	runtimeState := s.runtime[id]
	if runtimeState == nil || runtimeState.status != "armed" || !runtimeState.deadline.Equal(deadline) {
		s.mu.Unlock()
		return
	}
	job := s.claimNukeLocked(id, "No password was entered within 10 seconds.")
	s.mu.Unlock()
	if job != nil {
		go s.runNuke(job)
	}
}

func (s *VaultService) LockVault(id string) error {
	s.mu.Lock()
	runtimeState := s.runtime[id]
	if runtimeState == nil || runtimeState.status != "mounted" {
		s.mu.Unlock()
		return errors.New("vault is not mounted")
	}
	session := runtimeState.session
	mount := runtimeState.mount
	delete(s.runtime, id)
	s.mu.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	unmountErr := s.mounter.Unmount(ctx, mount)
	cancel()
	closeErr := session.Close()
	s.emitEvent(VaultEvent{VaultID: id, Status: "locked", Message: "Vault locked."})
	return errors.Join(unmountErr, closeErr)
}

func (s *VaultService) LockVaultAndQuit(id string) error {
	if err := s.LockVault(id); err != nil {
		return err
	}
	s.quit()
	return nil
}

func (s *VaultService) DestroyVault(id string) (UnlockState, error) {
	s.mu.Lock()
	runtimeState := s.runtime[id]
	if runtimeState == nil || runtimeState.status != "mounted" {
		s.mu.Unlock()
		return UnlockState{}, errors.New("vault must be unlocked before manual destruction")
	}
	job := s.claimNukeLocked(id, "Manual destruction was confirmed after unlocking the vault.")
	state := stateFromRuntime(id, runtimeState, "Manual destruction confirmed. Nuke started.")
	state.Status = "nuking"
	s.mu.Unlock()
	if job == nil {
		return UnlockState{}, errors.New("vault destruction could not be started")
	}
	go s.runNuke(job)
	return state, nil
}

func (s *VaultService) RevealVault(id string) error {
	s.mu.Lock()
	runtimeState := s.runtime[id]
	if runtimeState == nil || runtimeState.status != "mounted" {
		s.mu.Unlock()
		return errors.New("vault is not mounted")
	}
	mount := runtimeState.mount
	s.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return s.mounter.Reveal(ctx, mount)
}

func (s *VaultService) ServiceShutdown() error {
	s.mu.Lock()
	states := make([]*runtimeVault, 0, len(s.runtime))
	for id, runtimeState := range s.runtime {
		if runtimeState.timer != nil {
			runtimeState.timer.Stop()
		}
		if runtimeState.status != "wiping" {
			states = append(states, runtimeState)
			delete(s.runtime, id)
		}
	}
	s.mu.Unlock()
	var result error
	for _, runtimeState := range states {
		if runtimeState.session == nil {
			continue
		}
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		unmountErr := s.mounter.Unmount(ctx, runtimeState.mount)
		cancel()
		result = errors.Join(result, unmountErr, runtimeState.session.Close())
	}
	s.nukeWG.Wait()
	return result
}

func (s *VaultService) queueNuke(id, reason string) bool {
	s.mu.Lock()
	job := s.claimNukeLocked(id, reason)
	s.mu.Unlock()
	if job == nil {
		return false
	}
	go s.runNuke(job)
	return true
}

func (s *VaultService) claimNukeLocked(id, reason string) *nukeJob {
	runtimeState := s.runtime[id]
	if runtimeState == nil || runtimeState.status == "wiping" {
		return nil
	}
	if runtimeState.timer != nil {
		runtimeState.timer.Stop()
	}
	runtimeState.status = "wiping"
	s.nukeWG.Add(1)
	return &nukeJob{
		id:            id,
		reason:        reason,
		containerPath: runtimeState.path,
		vaultRoot:     runtimeState.root,
		runtimeState:  runtimeState,
		session:       runtimeState.session,
		mount:         runtimeState.mount,
	}
}

func (s *VaultService) runNuke(job *nukeJob) {
	defer s.nukeWG.Done()
	s.emitEvent(VaultEvent{VaultID: job.id, Status: "wiping", Message: job.reason, Phase: "closing-session"})
	if job.session != nil {
		// Destruction must not wait for or persist an unfinished WebDAV upload.
		// Cut the local server and discard the in-memory key before unmounting.
		_ = job.session.Destroy()
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		_ = s.mounter.ForceUnmount(ctx, job.mount)
		cancel()
	}
	err := vault.Wipe(job.containerPath, job.vaultRoot, func(update vault.WipeProgress) {
		s.emitEvent(VaultEvent{VaultID: job.id, Status: "wiping", Message: job.reason, Phase: update.Phase, Percent: update.Percent})
	})
	s.mu.Lock()
	if s.runtime[job.id] == job.runtimeState {
		delete(s.runtime, job.id)
	}
	s.mu.Unlock()
	if err != nil {
		s.emitEvent(VaultEvent{VaultID: job.id, Status: "error", Message: err.Error()})
		return
	}
	_ = s.clearChallengeState(job.id)
	s.emitEvent(VaultEvent{VaultID: job.id, Status: "destroyed", Message: "The container was cryptographically nuked, overwritten, and deleted.", Phase: "deleted", Percent: 100})
}

func (s *VaultService) emitEvent(event VaultEvent) {
	s.mu.Lock()
	emit := s.emit
	s.mu.Unlock()
	if emit != nil {
		emit("vault:state", event)
	}
}

func stateFromRuntime(id string, runtimeState *runtimeVault, message string) UnlockState {
	return UnlockState{
		VaultID:  id,
		Status:   runtimeState.status,
		Message:  message,
		Attempts: runtimeState.attempts,
		Deadline: runtimeState.deadline.UnixMilli(),
		Mount:    runtimeState.mount,
	}
}
