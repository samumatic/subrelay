package model

import "time"

type Connector struct {
	ID           string   `json:"id"`
	Name         string   `json:"name"`
	Category     string   `json:"category"`
	Capabilities []string `json:"capabilities"`
	Status       string   `json:"status"`
}

type Subscription struct {
	ID        string    `json:"id"`
	Title     string    `json:"title"`
	ChannelID string    `json:"channelId"`
	Source    string    `json:"source"`
	Groups    []string  `json:"groups,omitempty"`
	UpdatedAt time.Time `json:"updatedAt"`
}

// WatchedVideo records that the user watched a YouTube video, on any synced
// app. Watched state only ever accumulates: nothing is un-watched by a sync.
type WatchedVideo struct {
	VideoID   string    `json:"videoId"`
	WatchedAt time.Time `json:"watchedAt"`
	Title     string    `json:"title,omitempty"`
	ChannelID string    `json:"channelId,omitempty"`
	Source    string    `json:"source,omitempty"`
}

type SubscriptionVersionSummary struct {
	ID                int64     `json:"id"`
	CreatedAt         time.Time `json:"createdAt"`
	SubscriptionCount int       `json:"subscriptionCount"`
}

type SubscriptionVersion struct {
	SubscriptionVersionSummary
	Subscriptions []Subscription `json:"subscriptions"`
}

type AppSettings struct {
	BaseURL                   string `json:"baseUrl"`
	Timezone                  string `json:"timezone"`
	SyncIntervalMinutes       int    `json:"syncIntervalMinutes"`
	ImportRetentionDays       int    `json:"importRetentionDays"`
	AutoMergeImports          bool   `json:"autoMergeImports"`
	EnableUserRegistration    bool   `json:"enableUserRegistration"`
	DisableEmailPasswordLogin bool   `json:"disableEmailPasswordLogin"`
	EnableCompanionUploads    bool   `json:"enableCompanionUploads"`
	EnableInvidiousSync       bool   `json:"enableInvidiousSync"`
	EnableTubeShelfSync       bool   `json:"enableTubeShelfSync"`
	EnableYouTubeImport       bool   `json:"enableYouTubeImport"`
	InvidiousInstance         string `json:"invidiousInstance"`
	TubeShelfEndpoint         string `json:"tubeShelfEndpoint"`
	Notes                     string `json:"notes"`
	OidcEnabled               bool   `json:"oidcEnabled"`
	OidcProviderId            string `json:"oidcProviderId"`
	OidcProviderName          string `json:"oidcProviderName"`
	OidcDiscoveryUrl          string `json:"oidcDiscoveryUrl"`
	OidcClientId              string `json:"oidcClientId"`
	OidcClientSecret          string `json:"oidcClientSecret"`
	OidcScopes                string `json:"oidcScopes"`
	OidcPkce                  bool   `json:"oidcPkce"`
}
