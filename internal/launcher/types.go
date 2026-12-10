package launcher

import "time"

const (
	AppName       = "Norvale Launcher"
	AppBinary     = "norvale-launcher"
	AppVersion    = "0.1.0"
	AppIdentifier = "com.norvale.launcher"

	AccountOffline = "offline"
	AccountElyBy   = "elyby"

	ElyByServerURL      = "https://ely.by/api/authlib-injector"
	ElyByAuthServerURL  = "https://authserver.ely.by"
	ElyBySessionServer  = "https://sessionserver.ely.by"
	AuthlibInjectorRepo = "https://authlib-injector.yushi.moe"

	EventProgress  = "launcher:progress"
	EventLog       = "launcher:log"
	EventStatus    = "launcher:status"
	EventAccounts  = "launcher:accounts"
	EventInstances = "launcher:instances"
)

// Instance is an isolated Minecraft instance. GamePath optionally overrides
// the isolated <data>/instances/<id>/minecraft directory.
type Instance struct {
	ID               string     `json:"id"`
	Name             string     `json:"name"`
	Version          string     `json:"version"`
	RAM              int        `json:"ram"`
	AccountType      string     `json:"accountType"`
	AccountID        string     `json:"accountID,omitempty"`
	GamePath         string     `json:"gamePath,omitempty"`
	ModLoader        string     `json:"modLoader,omitempty"`
	ModLoaderVersion string     `json:"modLoaderVersion,omitempty"`
	CreatedAt        time.Time  `json:"createdAt"`
	LastPlayed       *time.Time `json:"lastPlayed,omitempty"`
}

type CreateInstanceRequest struct {
	Name             string `json:"name"`
	Version          string `json:"version"`
	RAM              int    `json:"ram"`
	AccountType      string `json:"accountType"`
	AccountID        string `json:"accountID,omitempty"`
	GamePath         string `json:"gamePath,omitempty"`
	ModLoader        string `json:"modLoader,omitempty"`
	ModLoaderVersion string `json:"modLoaderVersion,omitempty"`
}

type UpdateInstanceRequest struct {
	ID               string `json:"id"`
	Name             string `json:"name"`
	Version          string `json:"version"`
	RAM              int    `json:"ram"`
	AccountType      string `json:"accountType"`
	AccountID        string `json:"accountID,omitempty"`
	GamePath         string `json:"gamePath,omitempty"`
	ModLoader        string `json:"modLoader,omitempty"`
	ModLoaderVersion string `json:"modLoaderVersion,omitempty"`
}

// Account contains secrets. It is persisted locally but never returned to the
// frontend; AccountView is the only account representation exposed by Wails.
type Account struct {
	ID          string     `json:"id"`
	Type        string     `json:"type"`
	Username    string     `json:"username"`
	UUID        string     `json:"uuid"`
	AccessToken string     `json:"accessToken,omitempty"`
	ClientToken string     `json:"clientToken,omitempty"`
	ServerURL   string     `json:"serverURL,omitempty"`
	SkinURL     string     `json:"skinURL,omitempty"`
	CreatedAt   time.Time  `json:"createdAt"`
	LastUsed    *time.Time `json:"lastUsed,omitempty"`
}

type AccountView struct {
	ID       string `json:"id"`
	Type     string `json:"type"`
	Username string `json:"username"`
	UUID     string `json:"uuid"`
	SkinURL  string `json:"skinURL,omitempty"`
	Selected bool   `json:"selected"`
	Cached   bool   `json:"cached"`
}

type ElyByLoginRequest struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

type State struct {
	Instances          []Instance       `json:"instances"`
	Accounts           []Account        `json:"accounts"`
	SelectedAccountID  string           `json:"selectedAccountID,omitempty"`
	SelectedInstanceID string           `json:"selectedInstanceID,omitempty"`
	Wallpaper          string           `json:"wallpaper,omitempty"`
	Settings           LauncherSettings `json:"settings"`
}

type VersionInfo struct {
	ID          string    `json:"id"`
	Type        string    `json:"type"`
	ReleaseTime time.Time `json:"releaseTime"`
	URL         string    `json:"url,omitempty"`
	SHA1        string    `json:"sha1,omitempty"`
}

type VersionList struct {
	Versions       []VersionInfo `json:"versions"`
	LatestRelease  string        `json:"latestRelease"`
	LatestSnapshot string        `json:"latestSnapshot"`
	Cached         bool          `json:"cached"`
	Offline        bool          `json:"offline"`
}

type Progress struct {
	Phase      string  `json:"phase"`
	Message    string  `json:"message"`
	Current    int     `json:"current"`
	Total      int     `json:"total"`
	Percent    float64 `json:"percent"`
	InstanceID string  `json:"instanceID,omitempty"`
	Error      string  `json:"error,omitempty"`
}

type LogLine struct {
	Time       time.Time `json:"time"`
	Stream     string    `json:"stream"`
	Text       string    `json:"text"`
	InstanceID string    `json:"instanceID,omitempty"`
}

type Session struct {
	Username    string `json:"username"`
	UUID        string `json:"uuid"`
	AccessToken string `json:"-"`
	UserType    string `json:"userType"`
	ClientToken string `json:"-"`
	ElyBy       bool   `json:"elyby"`
}

type LaunchCommand struct {
	JavaPath  string   `json:"javaPath"`
	Arguments []string `json:"arguments"`
	Directory string   `json:"directory"`
	Classpath string   `json:"classpath"`
	VersionID string   `json:"versionID"`
}

func OfflineSession(username string) Session {
	username = stringsTrim(username)
	if username == "" {
		username = "Player"
	}
	return Session{
		Username:    username,
		UUID:        OfflineUUID(username),
		AccessToken: "offline",
		UserType:    "offline",
		ClientToken: newUUID(),
		ElyBy:       false,
	}
}

func SessionFromAccount(account Account) Session {
	if account.Type == AccountElyBy {
		username := stringsTrim(account.Username)
		if username == "" {
			username = "Player"
		}
		uuid := NormalizeUUID(account.UUID)
		if uuid == "" {
			uuid = OfflineUUID(username)
		}
		accessToken := account.AccessToken
		if accessToken == "" {
			accessToken = "offline"
		}
		clientToken := account.ClientToken
		if clientToken == "" {
			clientToken = newUUID()
		}
		serverURL := account.ServerURL
		if serverURL == "" {
			serverURL = ElyByServerURL
		}
		_ = serverURL // The JVM agent uses ElyByServerURL; retained for cache compatibility.
		return Session{
			Username:    username,
			UUID:        uuid,
			AccessToken: accessToken,
			UserType:    "mojang",
			ClientToken: clientToken,
			ElyBy:       true,
		}
	}
	return OfflineSession(account.Username)
}
