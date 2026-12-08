package launcher

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

type ElyByProfile struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type ElyByAuthResponse struct {
	AccessToken       string         `json:"accessToken"`
	ClientToken       string         `json:"clientToken"`
	SelectedProfile   *ElyByProfile  `json:"selectedProfile"`
	AvailableProfiles []ElyByProfile `json:"availableProfiles"`
}

type ElyBySessionProfile struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Properties []struct {
		Name  string `json:"name"`
		Value string `json:"value"`
	} `json:"properties"`
}

func AuthenticateElyBy(ctx context.Context, username, password string) (Account, error) {
	username = strings.TrimSpace(username)
	if username == "" {
		return Account{}, fmt.Errorf("Ely.by username or email is required")
	}
	if password == "" {
		return Account{}, fmt.Errorf("Ely.by password is required")
	}
	clientToken := newUUID()
	requestBody := map[string]any{
		"agent": map[string]any{"name": "Minecraft", "version": 1},
		// Ely.by accepts its username or account email plus password. The password
		// is used only for this request and is never written to local state.
		"username":    username,
		"password":    password,
		"clientToken": clientToken,
		"requestUser": true,
	}
	var response ElyByAuthResponse
	err := postJSON(ctx, defaultHTTPClient(), ElyByAuthServerURL+"/auth/authenticate", requestBody, &response)
	// Best effort to drop references; caller also clears its request copy.
	requestBody["password"] = ""
	password = ""
	if err != nil {
		return Account{}, fmt.Errorf("Ely.by login failed: %w", err)
	}
	if response.AccessToken == "" {
		return Account{}, fmt.Errorf("Ely.by login failed: no access token returned")
	}

	profile := ElyByProfile{}
	if response.SelectedProfile != nil {
		profile = *response.SelectedProfile
	}
	if profile.ID == "" || profile.Name == "" {
		if len(response.AvailableProfiles) > 0 {
			profile = response.AvailableProfiles[0]
		}
	}
	if profile.Name == "" {
		return Account{}, fmt.Errorf("Ely.by login failed: no Minecraft profile returned")
	}
	if profile.ID == "" {
		profile.ID = OfflineUUID(profile.Name)
	}
	if response.ClientToken == "" {
		response.ClientToken = clientToken
	}
	uuid := NormalizeUUID(profile.ID)
	if uuid == "" {
		uuid = OfflineUUID(profile.Name)
	}

	skinURL := FetchSkinURL(ctx, profile.ID, profile.Name)
	if skinURL == "" {
		skinURL = defaultSkinURL(profile.Name)
	}
	return Account{
		Type:        AccountElyBy,
		Username:    profile.Name,
		UUID:        uuid,
		AccessToken: response.AccessToken,
		ClientToken: response.ClientToken,
		ServerURL:   ElyByServerURL,
		SkinURL:     skinURL,
		CreatedAt:   time.Now().UTC(),
	}, nil
}

func postJSON(ctx context.Context, client *http.Client, url string, requestBody any, responseOut any) error {
	if client == nil {
		client = defaultHTTPClient()
	}
	var sensitive []string
	if values, ok := requestBody.(map[string]any); ok {
		if password, ok := values["password"].(string); ok && password != "" {
			sensitive = append(sensitive, password)
		}
		if token, ok := values["accessToken"].(string); ok && token != "" {
			sensitive = append(sensitive, token)
		}
		defer func() { values["password"] = "" }()
	}
	body, err := json.Marshal(requestBody)
	if err != nil {
		return err
	}
	defer func() {
		for i := range body {
			body[i] = 0
		}
	}()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", userAgent)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		// Authentication error bodies can echo request data. Do not include them
		// in logs or returned UI errors. Surface only Ely.by's safe errorMessage
		// field when it is a short, ordinary message.
		var apiError struct {
			ErrorMessage string `json:"errorMessage"`
			Error        string `json:"error"`
		}
		_ = json.NewDecoder(io.LimitReader(resp.Body, 16<<10)).Decode(&apiError)
		message := apiError.ErrorMessage
		if message == "" {
			message = apiError.Error
		}
		if len(message) > 300 {
			message = message[:300]
		}
		if message != "" {
			return fmt.Errorf("HTTP %s: %s", resp.Status, redactSecrets(message, sensitive))
		}
		return fmt.Errorf("HTTP %s", resp.Status)
	}
	if responseOut == nil {
		return nil
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(responseOut); err != nil {
		return err
	}
	return nil
}

func FetchSkinURL(ctx context.Context, uuid, username string) string {
	requestCtx := ctx
	if requestCtx == nil {
		requestCtx = context.Background()
	}
	client := defaultHTTPClient()
	username = strings.TrimSpace(username)
	if username != "" {
		profileURL := "https://skinsystem.ely.by/profile/" + url.PathEscape(username) + "?unsigned=false"
		if data, err := fetchURL(requestCtx, client, profileURL, 1<<20); err == nil {
			if skinURL := extractSkinURL(data); skinURL != "" {
				return skinURL
			}
		}
	}

	compact := strings.ReplaceAll(strings.TrimSpace(uuid), "-", "")
	if compact != "" {
		data, err := fetchURL(requestCtx, client, ElyBySessionServer+"/session/minecraft/profile/"+compact, 1<<20)
		if err == nil {
			if skinURL := extractSkinURL(data); skinURL != "" {
				return skinURL
			}
		}
	}
	return ""
}

func extractSkinURL(data []byte) string {
	var profile ElyBySessionProfile
	if err := json.Unmarshal(data, &profile); err != nil {
		return ""
	}
	for _, property := range profile.Properties {
		if !strings.EqualFold(property.Name, "textures") {
			continue
		}
		decoded, err := base64.StdEncoding.DecodeString(property.Value)
		if err != nil {
			continue
		}
		var textures struct {
			Textures map[string]struct {
				URL string `json:"url"`
			} `json:"textures"`
		}
		if err := json.Unmarshal(decoded, &textures); err != nil {
			continue
		}
		if skin, ok := textures.Textures["SKIN"]; ok && skin.URL != "" {
			return skin.URL
		}
	}
	return ""
}

func defaultSkinURL(username string) string {
	if username == "" {
		return ""
	}
	return "https://skinsystem.ely.by/skins/" + url.PathEscape(username) + ".png"
}
