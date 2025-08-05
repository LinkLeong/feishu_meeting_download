package notification

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	"zima-echo-app/pkg/config"
	"zima-echo-app/pkg/feishu"
)

// NotificationService 通知服务
type NotificationService struct {
	config     *config.AppConfig
	httpClient *http.Client
}

// NewNotificationService 创建通知服务
func NewNotificationService(cfg *config.AppConfig) *NotificationService {
	return &NotificationService{
		config: cfg,
		httpClient: &http.Client{
			Timeout: 10 * time.Second,
		},
	}
}

// FeishuMessage 飞书消息结构
type FeishuMessage struct {
	MsgType string `json:"msg_type"`
	Content struct {
		Text string `json:"text"`
	} `json:"content"`
}

// SendDownloadCompleteNotification 发送下载完成通知
func (n *NotificationService) SendDownloadCompleteNotification(task *feishu.DownloadTask) error {
	notificationConfig := n.config.GetNotificationConfig()
	
	if !notificationConfig.EnableNotification || !notificationConfig.NotifyOnSuccess {
		return nil
	}
	
	if notificationConfig.WebhookURL == "" {
		return fmt.Errorf("webhook URL未配置")
	}
	
	message := fmt.Sprintf("✅ 会议下载完成\n\n"+
		"会议主题: %s\n"+
		"会议号: %s\n"+
		"下载文件数: %d\n"+
		"完成时间: %s",
		task.Topic,
		task.MeetingNo,
		len(task.Files),
		task.CompletedAt.Format("2006-01-02 15:04:05"))
	
	return n.sendFeishuMessage(notificationConfig.WebhookURL, message)
}

// SendDownloadFailedNotification 发送下载失败通知
func (n *NotificationService) SendDownloadFailedNotification(task *feishu.DownloadTask) error {
	notificationConfig := n.config.GetNotificationConfig()
	
	if !notificationConfig.EnableNotification || !notificationConfig.NotifyOnFailure {
		return nil
	}
	
	if notificationConfig.WebhookURL == "" {
		return fmt.Errorf("webhook URL未配置")
	}
	
	message := fmt.Sprintf("❌ 会议下载失败\n\n"+
		"会议主题: %s\n"+
		"会议号: %s\n"+
		"失败原因: %s\n"+
		"失败时间: %s",
		task.Topic,
		task.MeetingNo,
		task.Error,
		time.Now().Format("2006-01-02 15:04:05"))
	
	return n.sendFeishuMessage(notificationConfig.WebhookURL, message)
}

// SendAutoDownloadSummaryNotification 发送自动下载汇总通知
func (n *NotificationService) SendAutoDownloadSummaryNotification(successCount, failCount int, date string) error {
	notificationConfig := n.config.GetNotificationConfig()
	
	if !notificationConfig.EnableNotification {
		return nil
	}
	
	if notificationConfig.WebhookURL == "" {
		return fmt.Errorf("webhook URL未配置")
	}
	
	var message string
	if failCount == 0 {
		message = fmt.Sprintf("✅ 自动下载任务完成\n\n"+
			"日期: %s\n"+
			"成功下载: %d 个会议\n"+
			"失败: %d 个\n"+
			"完成时间: %s",
			date,
			successCount,
			failCount,
			time.Now().Format("2006-01-02 15:04:05"))
	} else {
		message = fmt.Sprintf("⚠️ 自动下载任务完成（有失败）\n\n"+
			"日期: %s\n"+
			"成功下载: %d 个会议\n"+
			"失败: %d 个\n"+
			"完成时间: %s",
			date,
			successCount,
			failCount,
			time.Now().Format("2006-01-02 15:04:05"))
	}
	
	return n.sendFeishuMessage(notificationConfig.WebhookURL, message)
}

// sendFeishuMessage 发送飞书消息
func (n *NotificationService) sendFeishuMessage(webhookURL, text string) error {
	message := FeishuMessage{
		MsgType: "text",
		Content: struct {
			Text string `json:"text"`
		}{
			Text: text,
		},
	}
	
	jsonData, err := json.Marshal(message)
	if err != nil {
		return fmt.Errorf("序列化消息失败: %v", err)
	}
	
	resp, err := n.httpClient.Post(webhookURL, "application/json", bytes.NewBuffer(jsonData))
	if err != nil {
		return fmt.Errorf("发送消息失败: %v", err)
	}
	defer resp.Body.Close()
	
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("发送消息失败，状态码: %d", resp.StatusCode)
	}
	
	fmt.Printf("飞书通知发送成功: %s\n", text)
	return nil
}

// TestNotification 测试通知
func (n *NotificationService) TestNotification() error {
	notificationConfig := n.config.GetNotificationConfig()
	
	if !notificationConfig.EnableNotification {
		return fmt.Errorf("通知功能未启用")
	}
	
	if notificationConfig.WebhookURL == "" {
		return fmt.Errorf("webhook URL未配置")
	}
	
	message := fmt.Sprintf("🔔 飞书机器人测试消息\n\n"+
		"这是一条测试消息，用于验证飞书机器人配置是否正确。\n"+
		"发送时间: %s",
		time.Now().Format("2006-01-02 15:04:05"))
	
	return n.sendFeishuMessage(notificationConfig.WebhookURL, message)
}
