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
  UpdatedAt time.Time `json:"updatedAt"`
}

type SyncPreview struct {
  Additions int `json:"additions"`
  Updates   int `json:"updates"`
  Removals  int `json:"removals"`
}
