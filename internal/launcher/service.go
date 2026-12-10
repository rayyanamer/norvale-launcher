package launcher

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

const maxLogLines = 5000

type Service struct {
	mu sync.Mutex

	dataDir      string
	cacheDir     string
	instancesDir string
	statePath    string
	state        State
	minecraft    *Minecraft

	emit     func(name string, data any)
	logs     []LogLine
	progress Progress
	running  map[string]context.CancelFunc

	shutdownOnce sync.Once
}

func DefaultDataDir() (string, error) {
	if override := strings.TrimSpace(os.Getenv("NORVALE_LAUNCHER_DATA_DIR")); override != "" {
		return override, nil
	}
	configDir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(configDir, "NorvaleLauncher"), nil
}

func NewService(dataDir string) (*Service, error) {
	if strings.TrimSpace(dataDir) == "" {
		var err error
		dataDir, err = DefaultDataDir()
		if err != nil {
			return nil, err
		}
	}
	dataDir, err := filepath.Abs(dataDir)
	if err != nil {
		return nil, err
	}
	cacheDir := filepath.Join(dataDir, "cache")
	instancesDir := filepath.Join(dataDir, "instances")
	if err := os.MkdirAll(cacheDir, 0o755); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(instancesDir, 0o755); err != nil {
		return nil, err
	}

	s := &Service{
		dataDir:      dataDir,
		cacheDir:     cacheDir,
		instancesDir: instancesDir,
		statePath:    filepath.Join(dataDir, "state.json"),
		state: State{
			Instances: []Instance{},
			Accounts:  []Account{},
			Settings:  DefaultSettings(),
		},
		minecraft: NewMinecraft(cacheDir),
		running:   make(map[string]context.CancelFunc),
		progress:  Progress{Phase: "idle", Message: "Ready"},
	}
	if err := s.loadState(); err != nil {
		return nil, err
	}
	return s, nil
}

//wails:ignore
func (s *Service) SetEmitter(emit func(name string, data any)) {
	s.mu.Lock()
	s.emit = emit
	s.mu.Unlock()
}

//wails:ignore
func (s *Service) Shutdown() {
	s.shutdownOnce.Do(func() {
		s.mu.Lock()
		cancels := make([]context.CancelFunc, 0, len(s.running))
		for _, cancel := range s.running {
			cancels = append(cancels, cancel)
		}
		s.mu.Unlock()
		for _, cancel := range cancels {
			cancel()
		}
	})
}

func (s *Service) loadState() error {
	data, err := os.ReadFile(s.statePath)
	if err != nil {
		if os.IsNotExist(err) {
			return s.saveLocked()
		}
		return err
	}
	var loaded State
	if err := json.Unmarshal(data, &loaded); err != nil {
		// Never overwrite an unreadable/corrupt local state file. Keep it for
		// recovery and start a separate in-memory state rather than losing data.
		return fmt.Errorf("could not read local launcher state %s: %w", s.statePath, err)
	}
	if loaded.Instances == nil {
		loaded.Instances = []Instance{}
	}
	if loaded.Accounts == nil {
		loaded.Accounts = []Account{}
	}
	if loaded.Settings == (LauncherSettings{}) {
		loaded.Settings = DefaultSettings()
	} else {
		loaded.Settings, err = normalizeSettings(loaded.Settings)
		if err != nil {
			return err
		}
	}
	s.state = loaded
	s.applySettingsLocked()
	return nil
}

func (s *Service) saveLocked() error {
	if s.state.Instances == nil {
		s.state.Instances = []Instance{}
	}
	if s.state.Accounts == nil {
		s.state.Accounts = []Account{}
	}
	data, err := json.MarshalIndent(s.state, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	if err := os.MkdirAll(filepath.Dir(s.statePath), 0o755); err != nil {
		return err
	}
	if err := atomicWriteFile(s.statePath, data, 0o600); err != nil {
		return err
	}
	return nil
}

func (s *Service) emitEvent(name string, data any) {
	// Callers may hold s.mu while publishing a snapshot. Event delivery itself
	// does not touch launcher state, so no nested locking is needed here.
	emit := s.emit
	if emit != nil {
		emit(name, data)
	}
}

func (s *Service) instanceRoot(id string) (string, error) {
	if id == "" || safeSlug(id) != id || strings.Contains(id, "..") {
		return "", fmt.Errorf("invalid instance ID")
	}
	root, err := safeJoin(s.instancesDir, id)
	if err != nil {
		return "", err
	}
	return root, nil
}

func (s *Service) instanceGameDir(id string) (string, error) {
	root, err := s.instanceRoot(id)
	if err != nil {
		return "", err
	}
	gameDir := filepath.Join(root, "minecraft")

	s.mu.Lock()
	instance, ok := s.findInstanceLocked(id)
	s.mu.Unlock()
	if ok && strings.TrimSpace(instance.GamePath) != "" {
		customPath, err := validateGamePath(instance.GamePath)
		if err != nil {
			return "", err
		}
		if customPath != "" {
			gameDir = customPath
		}
	}
	if err := ensureGameDirectory(gameDir); err != nil {
		return "", err
	}
	return gameDir, nil
}

func (s *Service) findInstanceLocked(id string) (Instance, bool) {
	for _, instance := range s.state.Instances {
		if instance.ID == id {
			return instance, true
		}
	}
	return Instance{}, false
}

func (s *Service) ListInstances() []Instance {
	s.mu.Lock()
	defer s.mu.Unlock()
	instances := append([]Instance{}, s.state.Instances...)
	sort.SliceStable(instances, func(i, j int) bool { return instances[i].CreatedAt.After(instances[j].CreatedAt) })
	return instances
}

func (s *Service) GetSelectedInstance() *Instance {
	s.mu.Lock()
	defer s.mu.Unlock()
	if instance, ok := s.findInstanceLocked(s.state.SelectedInstanceID); ok {
		copy := instance
		return &copy
	}
	if len(s.state.Instances) > 0 {
		copy := s.state.Instances[0]
		return &copy
	}
	return nil
}

func (s *Service) CreateInstance(request CreateInstanceRequest) (Instance, error) {
	name, err := validateInstanceName(request.Name)
	if err != nil {
		return Instance{}, err
	}
	version := strings.TrimSpace(request.Version)
	if version == "" {
		version, err = s.latestReleaseID(context.Background())
		if err != nil {
			return Instance{}, fmt.Errorf("choose a Minecraft version: %w", err)
		}
	}
	if len(version) > 128 || strings.ContainsAny(version, "\x00\r\n") {
		return Instance{}, fmt.Errorf("invalid Minecraft version")
	}
	accountType := request.AccountType
	if accountType == "" {
		accountType = AccountOffline
	}
	if !validAccountType(accountType) {
		return Instance{}, fmt.Errorf("account type must be offline or elyby")
	}
	modLoader := normalizeModLoader(request.ModLoader)
	if !validModLoader(modLoader) {
		return Instance{}, fmt.Errorf("unsupported mod loader")
	}
	modLoaderVersion, err := validateModLoaderVersion(request.ModLoaderVersion)
	if err != nil {
		return Instance{}, err
	}
	if modLoader == ModLoaderVanilla {
		modLoaderVersion = ""
	}
	gamePath, err := validateGamePath(request.GamePath)
	if err != nil {
		return Instance{}, err
	}

	id := safeSlug(name) + "-" + newUUID()[:8]
	instance := Instance{
		ID:               id,
		Name:             name,
		Version:          version,
		RAM:              clampRAM(request.RAM),
		AccountType:      accountType,
		AccountID:        strings.TrimSpace(request.AccountID),
		GamePath:         gamePath,
		ModLoader:        modLoader,
		ModLoaderVersion: modLoaderVersion,
		CreatedAt:        time.Now().UTC(),
	}
	if gamePath != "" {
		if err := ensureGameDirectory(gamePath); err != nil {
			return Instance{}, err
		}
	} else {
		root, err := s.instanceRoot(id)
		if err != nil {
			return Instance{}, err
		}
		if err := ensureGameDirectory(filepath.Join(root, "minecraft")); err != nil {
			return Instance{}, err
		}
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	// Re-check under lock in case another call created the same random ID.
	if _, exists := s.findInstanceLocked(id); exists {
		return Instance{}, fmt.Errorf("instance ID collision; try again")
	}
	if instance.AccountID != "" {
		if _, ok := s.findAccountLocked(instance.AccountID); !ok {
			return Instance{}, fmt.Errorf("account not found")
		}
	}
	s.state.Instances = append(s.state.Instances, instance)
	s.state.SelectedInstanceID = id
	if err := s.saveLocked(); err != nil {
		return Instance{}, err
	}
	s.emitEvent(EventInstances, s.listInstancesUnlocked())
	return instance, nil
}

func (s *Service) listInstancesUnlocked() []Instance {
	instances := append([]Instance{}, s.state.Instances...)
	return instances
}

func (s *Service) UpdateInstance(request UpdateInstanceRequest) (Instance, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.state.Instances {
		if s.state.Instances[i].ID != request.ID {
			continue
		}
		updated := s.state.Instances[i]
		if strings.TrimSpace(request.Name) != "" {
			name, err := validateInstanceName(request.Name)
			if err != nil {
				return Instance{}, err
			}
			updated.Name = name
		}
		if strings.TrimSpace(request.Version) != "" {
			updated.Version = strings.TrimSpace(request.Version)
		}
		if request.RAM > 0 {
			updated.RAM = clampRAM(request.RAM)
		}
		if request.AccountType != "" {
			if !validAccountType(request.AccountType) {
				return Instance{}, fmt.Errorf("account type must be offline or elyby")
			}
			updated.AccountType = request.AccountType
		}
		if request.AccountID != "" {
			if _, ok := s.findAccountLocked(request.AccountID); !ok {
				return Instance{}, fmt.Errorf("account not found")
			}
			updated.AccountID = request.AccountID
		}
		s.state.Instances[i] = updated
		if err := s.saveLocked(); err != nil {
			return Instance{}, err
		}
		s.emitEvent(EventInstances, s.listInstancesUnlocked())
		return updated, nil
	}
	return Instance{}, fmt.Errorf("instance not found")
}

func (s *Service) SetInstanceModLoader(instanceID, loader, loaderVersion string) (Instance, error) {
	loader = normalizeModLoader(loader)
	if !validModLoader(loader) {
		return Instance{}, fmt.Errorf("unsupported mod loader")
	}
	loaderVersion, err := validateModLoaderVersion(loaderVersion)
	if err != nil {
		return Instance{}, err
	}
	if loader == ModLoaderVanilla {
		loaderVersion = ""
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.state.Instances {
		if s.state.Instances[i].ID != instanceID {
			continue
		}
		s.state.Instances[i].ModLoader = loader
		s.state.Instances[i].ModLoaderVersion = loaderVersion
		if err := s.saveLocked(); err != nil {
			return Instance{}, err
		}
		s.emitEvent(EventInstances, s.listInstancesUnlocked())
		return s.state.Instances[i], nil
	}
	return Instance{}, fmt.Errorf("instance not found")
}

func (s *Service) SetInstanceGamePath(instanceID, gamePath string) (Instance, error) {
	gamePath, err := validateGamePath(gamePath)
	if err != nil {
		return Instance{}, err
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.state.Instances {
		if s.state.Instances[i].ID != instanceID {
			continue
		}
		if gamePath != "" {
			if err := ensureGameDirectory(gamePath); err != nil {
				return Instance{}, err
			}
		} else {
			root, err := s.instanceRoot(instanceID)
			if err != nil {
				return Instance{}, err
			}
			if err := ensureGameDirectory(filepath.Join(root, "minecraft")); err != nil {
				return Instance{}, err
			}
		}
		s.state.Instances[i].GamePath = gamePath
		if err := s.saveLocked(); err != nil {
			return Instance{}, err
		}
		s.emitEvent(EventInstances, s.listInstancesUnlocked())
		return s.state.Instances[i], nil
	}
	return Instance{}, fmt.Errorf("instance not found")
}

func (s *Service) SelectInstance(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.findInstanceLocked(id); !ok {
		return fmt.Errorf("instance not found")
	}
	s.state.SelectedInstanceID = id
	if err := s.saveLocked(); err != nil {
		return err
	}
	s.emitEvent(EventInstances, s.listInstancesUnlocked())
	return nil
}

func (s *Service) ListWallpapers() []Wallpaper { return ListWallpapers() }

func (s *Service) GetWallpaper() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !wallpaperExists(s.state.Wallpaper) {
		return DefaultWallpaper
	}
	return s.state.Wallpaper
}

func (s *Service) SetWallpaper(id string) error {
	if err := validateWallpaper(id); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.state.Wallpaper = id
	if err := s.saveLocked(); err != nil {
		return err
	}
	s.emitEvent(EventStatus, Progress{Phase: "idle", Message: "Wallpaper updated", Percent: 100})
	return nil
}

func (s *Service) ListVersions() (VersionList, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	return s.minecraft.ListVersions(ctx)
}

func (s *Service) latestReleaseID(ctx context.Context) (string, error) {
	versions, err := s.minecraft.ListVersions(ctx)
	if err != nil {
		return "", err
	}
	if versions.LatestRelease != "" {
		return versions.LatestRelease, nil
	}
	for _, version := range versions.Versions {
		if version.Type == "release" {
			return version.ID, nil
		}
	}
	return "", fmt.Errorf("no released versions available")
}

func (s *Service) findAccountLocked(id string) (Account, bool) {
	for _, account := range s.state.Accounts {
		if account.ID == id {
			return account, true
		}
	}
	return Account{}, false
}

func accountView(account Account, selected bool) AccountView {
	skinURL := account.SkinURL
	if skinURL == "" && account.Type == AccountElyBy && account.Username != "" {
		skinURL = defaultSkinURL(account.Username)
	}
	cached := true
	if account.Type == AccountElyBy {
		cached = account.AccessToken != "" && account.UUID != "" && account.Username != ""
	}
	return AccountView{
		ID:       account.ID,
		Type:     account.Type,
		Username: account.Username,
		UUID:     NormalizeUUID(account.UUID),
		SkinURL:  skinURL,
		Selected: selected,
		Cached:   cached,
	}
}

func (s *Service) ListAccounts() []AccountView {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.accountViewsLocked()
}

func (s *Service) AddOfflineAccount(username string) (AccountView, error) {
	username, err := validateUsername(username)
	if err != nil {
		return AccountView{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.state.Accounts {
		account := &s.state.Accounts[i]
		if account.Type == AccountOffline && strings.EqualFold(account.Username, username) {
			s.state.SelectedAccountID = account.ID
			if err := s.saveLocked(); err != nil {
				return AccountView{}, err
			}
			s.emitEvent(EventAccounts, s.accountViewsLocked())
			return accountView(*account, true), nil
		}
	}
	account := Account{
		ID:          "offline-" + newUUID()[:8],
		Type:        AccountOffline,
		Username:    username,
		UUID:        OfflineUUID(username),
		AccessToken: "offline",
		CreatedAt:   time.Now().UTC(),
	}
	s.state.Accounts = append(s.state.Accounts, account)
	s.state.SelectedAccountID = account.ID
	if err := s.saveLocked(); err != nil {
		return AccountView{}, err
	}
	s.emitEvent(EventAccounts, s.accountViewsLocked())
	return accountView(account, true), nil
}

func (s *Service) AddElyByAccount(request ElyByLoginRequest) (AccountView, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	request.Username = strings.TrimSpace(request.Username)
	if request.Username == "" {
		return AccountView{}, fmt.Errorf("Ely.by username or email is required")
	}
	if request.Password == "" {
		return AccountView{}, fmt.Errorf("Ely.by password is required")
	}
	account, err := AuthenticateElyBy(ctx, request.Username, request.Password)
	request.Password = "" // Do not retain password beyond authentication.
	if err != nil {
		return AccountView{}, err
	}
	account.ID = "elyby-" + newUUID()[:8]
	account.Type = AccountElyBy
	account.ServerURL = ElyByServerURL
	if account.CreatedAt.IsZero() {
		account.CreatedAt = time.Now().UTC()
	}
	if account.ClientToken == "" {
		account.ClientToken = newUUID()
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	// Replace an existing profile for the same UUID/username instead of
	// accumulating stale cached tokens, but preserve its local ID and history.
	for i := range s.state.Accounts {
		existing := &s.state.Accounts[i]
		if existing.Type != AccountElyBy {
			continue
		}
		sameProfile := (account.UUID != "" && strings.EqualFold(NormalizeUUID(existing.UUID), NormalizeUUID(account.UUID))) || strings.EqualFold(existing.Username, account.Username)
		if !sameProfile {
			continue
		}
		account.ID = existing.ID
		if account.SkinURL == "" {
			account.SkinURL = existing.SkinURL
		}
		s.state.Accounts[i] = account
		s.state.SelectedAccountID = account.ID
		if err := s.saveLocked(); err != nil {
			return AccountView{}, err
		}
		s.emitEvent(EventAccounts, s.accountViewsLocked())
		return accountView(account, true), nil
	}
	s.state.Accounts = append(s.state.Accounts, account)
	s.state.SelectedAccountID = account.ID
	if err := s.saveLocked(); err != nil {
		return AccountView{}, err
	}
	s.emitEvent(EventAccounts, s.accountViewsLocked())
	return accountView(account, true), nil
}

func (s *Service) SelectAccount(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.findAccountLocked(id); !ok {
		return fmt.Errorf("account not found")
	}
	s.state.SelectedAccountID = id
	if err := s.saveLocked(); err != nil {
		return err
	}
	// Prefer an instance matching the selected account's type only when it has no
	// explicit account binding; explicit per-instance choices are preserved.
	s.emitEvent(EventAccounts, s.accountViewsLocked())
	return nil
}

func (s *Service) RemoveAccount(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i, account := range s.state.Accounts {
		if account.ID != id {
			continue
		}
		s.state.Accounts = append(s.state.Accounts[:i], s.state.Accounts[i+1:]...)
		if s.state.SelectedAccountID == id {
			s.state.SelectedAccountID = ""
			if len(s.state.Accounts) > 0 {
				s.state.SelectedAccountID = s.state.Accounts[0].ID
			}
		}
		if err := s.saveLocked(); err != nil {
			return err
		}
		s.emitEvent(EventAccounts, s.accountViewsLocked())
		return nil
	}
	return fmt.Errorf("account not found")
}

func (s *Service) accountViewsLocked() []AccountView {
	views := make([]AccountView, 0, len(s.state.Accounts))
	for _, account := range s.state.Accounts {
		views = append(views, accountView(account, account.ID == s.state.SelectedAccountID))
	}
	return views
}

func (s *Service) sessionForInstance(instance Instance) Session {
	s.mu.Lock()
	defer s.mu.Unlock()

	accountType := instance.AccountType
	if accountType == "" {
		accountType = AccountOffline
	}
	var chosen *Account

	if instance.AccountID != "" {
		if account, ok := s.findAccountLocked(instance.AccountID); ok && account.Type == accountType {
			copy := account
			chosen = &copy
		}
	}
	if chosen == nil && instance.AccountID != "" {
		if account, ok := s.findAccountLocked(instance.AccountID); ok {
			copy := account
			chosen = &copy
		}
	}
	if chosen == nil {
		if selected, ok := s.findAccountLocked(s.state.SelectedAccountID); ok && selected.Type == accountType {
			copy := selected
			chosen = &copy
		}
	}
	if chosen == nil {
		for _, account := range s.state.Accounts {
			if account.Type == accountType {
				copy := account
				chosen = &copy
				break
			}
		}
	}
	if chosen == nil {
		if accountType == AccountElyBy {
			s.appendLogLocked("launcher", "No cached Ely.by profile found; launching in offline mode", instance.ID)
			offlineName := instance.Name
			if username, err := validateUsername(offlineName); err == nil {
				offlineName = username
			} else {
				offlineName = "Player"
			}
			return OfflineSession(offlineName)
		}
		return OfflineSession(instance.Name)
	}
	return SessionFromAccount(*chosen)
}

func (s *Service) OpenGameFolder(instanceID string) error {
	if strings.TrimSpace(instanceID) == "" {
		s.mu.Lock()
		instanceID = s.state.SelectedInstanceID
		if instanceID == "" && len(s.state.Instances) > 0 {
			instanceID = s.state.Instances[0].ID
		}
		s.mu.Unlock()
	}
	if instanceID == "" {
		return fmt.Errorf("create or select an instance first")
	}
	gameDir, err := s.instanceGameDir(instanceID)
	if err != nil {
		return err
	}
	if err := openDirectory(gameDir); err != nil {
		return err
	}
	return nil
}

func (s *Service) Play(instanceID string) error {
	s.mu.Lock()
	instance, ok := s.findInstanceLocked(instanceID)
	if !ok {
		s.mu.Unlock()
		return fmt.Errorf("instance not found")
	}
	if _, alreadyRunning := s.running[instanceID]; alreadyRunning {
		s.mu.Unlock()
		return fmt.Errorf("this instance is already running")
	}
	if _, err := s.instanceRoot(instanceID); err != nil {
		s.mu.Unlock()
		return err
	}
	s.state.SelectedInstanceID = instanceID
	for i := range s.state.Instances {
		if s.state.Instances[i].ID == instanceID {
			now := time.Now().UTC()
			s.state.Instances[i].LastPlayed = &now
			break
		}
	}
	if err := s.saveLocked(); err != nil {
		s.mu.Unlock()
		return err
	}
	ctx, cancel := context.WithCancel(context.Background())
	s.running[instanceID] = cancel
	s.mu.Unlock()

	session := s.sessionForInstance(instance)
	s.appendLog("launcher", fmt.Sprintf("Preparing %s (Minecraft %s)", instance.Name, instance.Version), instanceID)
	s.setProgress(Progress{Phase: "prepare", Message: "Preparing instance", Percent: 0, InstanceID: instanceID})

	go func() {
		var err error
		func() {
			defer func() {
				if recovered := recover(); recovered != nil {
					err = fmt.Errorf("launcher panic: %v", recovered)
				}
			}()
			var gameDir string
			gameDir, err = s.instanceGameDir(instanceID)
			if err == nil {
				err = s.minecraft.Run(ctx, instance, gameDir, session, instanceID, s.setProgress, func(line LogLine) {
					line.InstanceID = instanceID
					s.appendLogLine(line)
				})
			}
		}()

		cancel()
		s.mu.Lock()
		delete(s.running, instanceID)
		s.mu.Unlock()

		if err != nil {
			if errors.Is(err, context.Canceled) {
				s.appendLog("launcher", "Stopped", instanceID)
				s.setProgress(Progress{Phase: "stopped", Message: "Stopped", Percent: 0, InstanceID: instanceID})
			} else {
				safeErr := s.redact(err.Error())
				s.appendLog("launcher", "Error: "+safeErr, instanceID)
				s.setProgress(Progress{Phase: "error", Message: safeErr, Error: safeErr, InstanceID: instanceID})
			}
		} else {
			s.appendLog("launcher", "Minecraft exited", instanceID)
			s.setProgress(Progress{Phase: "idle", Message: "Minecraft exited", Percent: 100, InstanceID: instanceID})
		}
		s.emitEvent(EventInstances, s.ListInstances())
	}()

	return nil
}

func (s *Service) Stop(instanceID string) error {
	s.mu.Lock()
	cancel, ok := s.running[instanceID]
	s.mu.Unlock()
	if !ok {
		return fmt.Errorf("instance is not running")
	}
	cancel()
	return nil
}

func (s *Service) IsRunning(instanceID string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, ok := s.running[instanceID]
	return ok
}

func (s *Service) GetProgress() Progress {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.progress
}

func (s *Service) setProgress(progress Progress) {
	progress.Message = s.redact(progress.Message)
	progress.Error = s.redact(progress.Error)
	s.mu.Lock()
	s.progress = progress
	emit := s.emit
	s.mu.Unlock()
	if emit != nil {
		emit(EventProgress, progress)
	}
}

func (s *Service) GetLogs() []LogLine {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]LogLine{}, s.logs...)
}

func (s *Service) ClearLogs() {
	s.mu.Lock()
	s.logs = nil
	s.mu.Unlock()
	s.emitEvent(EventLog, []LogLine{})
}

func (s *Service) appendLog(stream, text, instanceID string) {
	s.appendLogLine(LogLine{Time: time.Now().UTC(), Stream: stream, Text: text, InstanceID: instanceID})
}

func (s *Service) appendLogLocked(stream, text, instanceID string) {
	// Caller holds s.mu.
	var secrets []string
	for _, account := range s.state.Accounts {
		if len(account.AccessToken) > 3 {
			secrets = append(secrets, account.AccessToken)
		}
		if len(account.ClientToken) > 3 {
			secrets = append(secrets, account.ClientToken)
		}
	}
	line := LogLine{Time: time.Now().UTC(), Stream: stream, Text: redactSecrets(text, secrets), InstanceID: instanceID}
	s.logs = append(s.logs, line)
	if len(s.logs) > maxLogLines {
		s.logs = append([]LogLine{}, s.logs[len(s.logs)-maxLogLines:]...)
	}
}

func (s *Service) appendLogLine(line LogLine) {
	if line.Time.IsZero() {
		line.Time = time.Now().UTC()
	}
	if line.Stream == "" {
		line.Stream = "stdout"
	}
	line.Text = s.redact(line.Text)
	line.Text = strings.ReplaceAll(line.Text, "\r", "")
	if len(line.Text) > 16384 {
		line.Text = line.Text[:16384] + "…"
	}
	s.mu.Lock()
	s.logs = append(s.logs, line)
	if len(s.logs) > maxLogLines {
		s.logs = append([]LogLine{}, s.logs[len(s.logs)-maxLogLines:]...)
	}
	emit := s.emit
	s.mu.Unlock()
	if emit != nil {
		emit(EventLog, line)
	}
}

func (s *Service) redact(text string) string {
	if text == "" {
		return ""
	}
	s.mu.Lock()
	var secrets []string
	for _, account := range s.state.Accounts {
		if len(account.AccessToken) > 3 {
			secrets = append(secrets, account.AccessToken)
		}
		if len(account.ClientToken) > 3 {
			secrets = append(secrets, account.ClientToken)
		}
	}
	s.mu.Unlock()
	return redactSecrets(text, secrets)
}

func redactSecrets(text string, secrets []string) string {
	for _, secret := range secrets {
		if secret != "" {
			text = strings.ReplaceAll(text, secret, "[redacted]")
		}
	}
	return text
}

func (s *Service) GetDataDir() string  { return s.dataDir }
func (s *Service) GetCacheDir() string { return s.cacheDir }
func (s *Service) GetAppInfo() map[string]string {
	return map[string]string{"name": AppName, "version": AppVersion, "elyByServer": ElyByServerURL}
}
