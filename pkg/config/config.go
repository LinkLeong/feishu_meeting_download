package config

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"
)

// FeishuConfig 飞书应用配置
type FeishuConfig struct {
	AppID           string `json:"app_id"`
	AppSecret       string `json:"app_secret"`
	BaseURL         string `json:"base_url"`
	CalendarID      string `json:"calendar_id"`
	UserAccessToken string `json:"user_access_token"`
	RefreshToken    string `json:"refresh_token"`
	TokenExpiry     int64  `json:"token_expiry"`   // Unix时间戳
	RefreshExpiry   int64  `json:"refresh_expiry"` // Unix时间戳
	RedirectURI     string `json:"redirect_uri"`
}

// DownloadConfig 下载配置
type DownloadConfig struct {
	DownloadPath     string `json:"download_path"`
	AutoDownload     bool   `json:"auto_download"`
	DownloadInterval string `json:"download_interval"` // daily, weekly
	MaxRetries       int    `json:"max_retries"`
}

// NotificationConfig 通知配置
type NotificationConfig struct {
	EnableNotification bool   `json:"enable_notification"`
	WebhookURL         string `json:"webhook_url"`
	NotifyOnSuccess    bool   `json:"notify_on_success"`
	NotifyOnFailure    bool   `json:"notify_on_failure"`
}

// AppConfig 应用总配置
type AppConfig struct {
	Feishu       FeishuConfig       `json:"feishu"`
	Download     DownloadConfig     `json:"download"`
	Notification NotificationConfig `json:"notification"`
	mu           sync.RWMutex
}

var (
	globalConfig *AppConfig
	configOnce   sync.Once
)

// GetConfig 获取全局配置实例
func GetConfig() *AppConfig {
	configOnce.Do(func() {
		globalConfig = &AppConfig{
			Feishu: FeishuConfig{
				BaseURL:     "https://open.feishu.cn",
				RedirectURI: "http://localhost:8080/auth/callback",
			},
			Download: DownloadConfig{
				DownloadPath:     "./downloads",
				AutoDownload:     false,
				DownloadInterval: "daily",
				MaxRetries:       3,
			},
			Notification: NotificationConfig{
				EnableNotification: false,
				WebhookURL:         "",
				NotifyOnSuccess:    true,
				NotifyOnFailure:    true,
			},
		}
		// 尝试从文件加载配置
		globalConfig.LoadFromFile()
	})
	return globalConfig
}

// LoadFromFile 从文件加载配置
func (c *AppConfig) LoadFromFile() error {
	c.mu.Lock()
	defer c.mu.Unlock()

	configPath := filepath.Join("data", "config.json")
	if _, err := os.Stat(configPath); os.IsNotExist(err) {
		return nil // 文件不存在，使用默认配置
	}

	data, err := os.ReadFile(configPath)
	if err != nil {
		return fmt.Errorf("读取配置文件失败: %v", err)
	}

	if err := json.Unmarshal(data, c); err != nil {
		return fmt.Errorf("解析配置文件失败: %v", err)
	}

	return nil
}

// SaveToFile 保存配置到文件
func (c *AppConfig) SaveToFile() error {
	c.mu.Lock()
	defer c.mu.Unlock()

	// 确保data目录存在
	if err := os.MkdirAll("data", 0755); err != nil {
		return fmt.Errorf("创建data目录失败: %v", err)
	}

	data, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return fmt.Errorf("序列化配置失败: %v", err)
	}

	configPath := filepath.Join("data", "config.json")
	if err := os.WriteFile(configPath, data, 0644); err != nil {
		return fmt.Errorf("写入配置文件失败: %v", err)
	}

	return nil
}

// UpdateFeishuConfig 更新飞书配置
func (c *AppConfig) UpdateFeishuConfig(appID, appSecret string) error {
	if appID == "" || appSecret == "" {
		return fmt.Errorf("AppID和AppSecret不能为空")
	}

	c.mu.Lock()
	c.Feishu.AppID = appID
	c.Feishu.AppSecret = appSecret
	c.mu.Unlock()

	return c.SaveToFile()
}

// UpdateCalendarID 更新日历ID
func (c *AppConfig) UpdateCalendarID(calendarID string) error {
	c.mu.Lock()
	c.Feishu.CalendarID = calendarID
	c.mu.Unlock()

	return c.SaveToFile()
}

// UpdateDownloadConfig 更新下载配置
func (c *AppConfig) UpdateDownloadConfig(downloadPath string, autoDownload bool, interval string) error {
	if downloadPath == "" {
		downloadPath = "./downloads"
	}

	// 确保下载目录存在
	if err := os.MkdirAll(downloadPath, 0755); err != nil {
		return fmt.Errorf("创建下载目录失败: %v", err)
	}

	c.mu.Lock()
	c.Download.DownloadPath = downloadPath
	c.Download.AutoDownload = autoDownload
	c.Download.DownloadInterval = interval
	c.mu.Unlock()

	return c.SaveToFile()
}

// GetFeishuConfig 获取飞书配置
func (c *AppConfig) GetFeishuConfig() FeishuConfig {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.Feishu
}

// GetDownloadConfig 获取下载配置
func (c *AppConfig) GetDownloadConfig() DownloadConfig {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.Download
}

// GetNotificationConfig 获取通知配置
func (c *AppConfig) GetNotificationConfig() NotificationConfig {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.Notification
}

// IsConfigured 检查是否已配置
func (c *AppConfig) IsConfigured() bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.Feishu.AppID != "" && c.Feishu.AppSecret != ""
}

// IsUserAuthorized 检查用户是否已授权
func (c *AppConfig) IsUserAuthorized() bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.Feishu.UserAccessToken != ""
}

// UpdateUserTokens 更新用户访问令牌
func (c *AppConfig) UpdateUserTokens(userAccessToken, refreshToken string, tokenExpiry, refreshExpiry int64) error {
	c.mu.Lock()
	c.Feishu.UserAccessToken = userAccessToken
	c.Feishu.RefreshToken = refreshToken
	c.Feishu.TokenExpiry = tokenExpiry
	c.Feishu.RefreshExpiry = refreshExpiry
	c.mu.Unlock()

	return c.SaveToFile()
}

// ClearUserTokens 清除用户令牌
func (c *AppConfig) ClearUserTokens() error {
	c.mu.Lock()
	c.Feishu.UserAccessToken = ""
	c.Feishu.RefreshToken = ""
	c.Feishu.TokenExpiry = 0
	c.Feishu.RefreshExpiry = 0
	c.mu.Unlock()

	return c.SaveToFile()
}

// UpdateNotificationConfig 更新通知配置
func (c *AppConfig) UpdateNotificationConfig(enableNotification bool, webhookURL string, notifyOnSuccess, notifyOnFailure bool) error {
	c.mu.Lock()
	c.Notification.EnableNotification = enableNotification
	c.Notification.WebhookURL = webhookURL
	c.Notification.NotifyOnSuccess = notifyOnSuccess
	c.Notification.NotifyOnFailure = notifyOnFailure
	c.mu.Unlock()

	return c.SaveToFile()
}
