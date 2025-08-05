package feishu

import (
	"strconv"
	"strings"
	"time"
)

// FeishuTime 飞书时间格式
type FeishuTime struct {
	Timestamp string `json:"timestamp"`
	Timezone  string `json:"timezone"`
}

// ToTime 转换为Go时间类型
func (ft FeishuTime) ToTime() (time.Time, error) {
	timestamp, err := strconv.ParseInt(ft.Timestamp, 10, 64)
	if err != nil {
		return time.Time{}, err
	}
	return time.Unix(timestamp, 0), nil
}

// FormatTime 格式化时间显示
func (ft FeishuTime) FormatTime() string {
	t, err := ft.ToTime()
	if err != nil {
		return ft.Timestamp
	}
	return t.Format("2006-01-02 15:04")
}

// AccessTokenResponse 获取访问令牌响应
type AccessTokenResponse struct {
	Code              int    `json:"code"`
	Msg               string `json:"msg"`
	TenantAccessToken string `json:"tenant_access_token"`
	Expire            int    `json:"expire"`
}

// UserAccessTokenResponse 用户访问令牌响应
type UserAccessTokenResponse struct {
	Code int    `json:"code"`
	Msg  string `json:"msg"`
	Data struct {
		AccessToken          string `json:"access_token"`
		TokenType            string `json:"token_type"`
		ExpiresIn            int    `json:"expires_in"`
		RefreshToken         string `json:"refresh_token"`
		RefreshExpiresIn     int    `json:"refresh_expires_in"`
		Scope                string `json:"scope"`
		Name                 string `json:"name"`
		EnName               string `json:"en_name"`
		AvatarURL            string `json:"avatar_url"`
		AvatarThumb          string `json:"avatar_thumb"`
		AvatarMiddle         string `json:"avatar_middle"`
		AvatarBig            string `json:"avatar_big"`
		OpenID               string `json:"open_id"`
		UnionID              string `json:"union_id"`
		Email                string `json:"email"`
		EnterpriseEmail      string `json:"enterprise_email"`
		UserID               string `json:"user_id"`
		Mobile               string `json:"mobile"`
		TenantKey            string `json:"tenant_key"`
		RefreshExpiresInDate int64  `json:"refresh_expires_in_date"`
		ExpiresInDate        int64  `json:"expires_in_date"`
	} `json:"data"`
}

// CalendarEvent 日历事件
type CalendarEvent struct {
	EventID     string     `json:"event_id"`
	Summary     string     `json:"summary"`
	Description string     `json:"description"`
	StartTime   FeishuTime `json:"start_time"`
	EndTime     FeishuTime `json:"end_time"`
	MeetingNo   string     `json:"meeting_no"`
	Location    string     `json:"location"`
	Status      string     `json:"status"`
	AppLink     string     `json:"app_link"`
	Organizer   struct {
		DisplayName string `json:"display_name"`
		UserID      string `json:"user_id"`
	} `json:"event_organizer"`
	VChat struct {
		MeetingURL string `json:"meeting_url"`
	} `json:"vchat"`
	MeetingSettings struct {
		Topic string `json:"topic"`
	} `json:"meeting_settings"`
}

// GetMeetingNo 从meeting_url中提取meeting_no
func (ce CalendarEvent) GetMeetingNo() string {
	if ce.VChat.MeetingURL == "" {
		return ""
	}
	// 从 https://vc.feishu.cn/j/838201192 中提取 838201192
	parts := strings.Split(ce.VChat.MeetingURL, "/")
	if len(parts) > 0 {
		return parts[len(parts)-1]
	}
	return ""
}

// GetTitle 获取事件标题，优先使用meeting_settings.topic，然后是summary
func (ce CalendarEvent) GetTitle() string {
	if ce.MeetingSettings.Topic != "" {
		return ce.MeetingSettings.Topic
	}
	if ce.Summary != "" {
		return ce.Summary
	}
	return ce.Organizer.DisplayName + "的会议"
}

// Calendar 日历信息
type Calendar struct {
	CalendarID  string `json:"calendar_id"`
	Summary     string `json:"summary"`
	Description string `json:"description"`
	Permissions string `json:"permissions"`
	Color       int    `json:"color"`
	Type        string `json:"type"`
}

// CalendarListResponse 日历列表响应
type CalendarListResponse struct {
	Code int    `json:"code"`
	Msg  string `json:"msg"`
	Data struct {
		HasMore      bool       `json:"has_more"`
		PageToken    string     `json:"page_token"`
		SyncToken    string     `json:"sync_token"`
		CalendarList []Calendar `json:"calendar_list"`
	} `json:"data"`
}

// CalendarEventListResponse 日历事件列表响应
type CalendarEventListResponse struct {
	Code int    `json:"code"`
	Msg  string `json:"msg"`
	Data struct {
		HasMore   bool            `json:"has_more"`
		PageToken string          `json:"page_token"`
		Items     []CalendarEvent `json:"items"`
	} `json:"data"`
}

// Meeting 会议信息
type Meeting struct {
	ID          string    `json:"id"`
	Topic       string    `json:"topic"`
	MeetingNo   string    `json:"meeting_no"`
	StartTime   time.Time `json:"start_time"`
	EndTime     time.Time `json:"end_time"`
	HostUser    string    `json:"host_user"`
	Status      int       `json:"status"`
	MeetingType int       `json:"meeting_type"`
}

// MeetingListResponse 会议列表响应
type MeetingListResponse struct {
	Code int    `json:"code"`
	Msg  string `json:"msg"`
	Data struct {
		HasMore       bool           `json:"has_more"`
		PageToken     string         `json:"page_token"`
		MeetingBriefs []MeetingBrief `json:"meeting_briefs"`
	} `json:"data"`
}

// MeetingBrief 会议简要信息
type MeetingBrief struct {
	ID        string `json:"id"`
	MeetingNo string `json:"meeting_no"`
	Topic     string `json:"topic"`
}

// RecordingFile 录制文件信息
type RecordingFile struct {
	URL      string `json:"url"`
	Duration string `json:"duration"` // API返回字符串格式的时长，单位毫秒
}

// MeetingRecordingResponse 会议录制响应
type MeetingRecordingResponse struct {
	Code int    `json:"code"`
	Msg  string `json:"msg"`
	Data struct {
		Recording RecordingFile `json:"recording"`
	} `json:"data"`
}

// MinuteMedia 妙记媒体文件
type MinuteMedia struct {
	MediaID   string `json:"media_id"`
	MediaType string `json:"media_type"` // video, audio
	URL       string `json:"url"`
	Duration  string `json:"duration"` // API返回字符串格式的时长
	FileSize  int64  `json:"file_size"`
}

// MinuteMediaResponse 妙记媒体响应
type MinuteMediaResponse struct {
	Code int    `json:"code"`
	Msg  string `json:"msg"`
	Data struct {
		Media MinuteMedia `json:"media"`
	} `json:"data"`
}

// MinuteTranscript 妙记文字转录
type MinuteTranscript struct {
	TranscriptID string                    `json:"transcript_id"`
	Segments     []MinuteTranscriptSegment `json:"segments"`
	Language     string                    `json:"language"`
	Duration     string                    `json:"duration"`
}

// MinuteTranscriptSegment 转录片段
type MinuteTranscriptSegment struct {
	StartTime string `json:"start_time"` // 开始时间，毫秒
	EndTime   string `json:"end_time"`   // 结束时间，毫秒
	Text      string `json:"text"`       // 转录文本
	Speaker   string `json:"speaker"`    // 说话人
}

// MinuteTranscriptResponse 妙记转录响应
type MinuteTranscriptResponse struct {
	Code int    `json:"code"`
	Msg  string `json:"msg"`
	Data struct {
		Transcript MinuteTranscript `json:"transcript"`
	} `json:"data"`
}

// DownloadTask 下载任务
type DownloadTask struct {
	ID          string           `json:"id"`
	MeetingID   string           `json:"meeting_id"`
	MeetingNo   string           `json:"meeting_no"`
	Topic       string           `json:"topic"`
	StartTime   time.Time        `json:"start_time"`
	Status      string           `json:"status"` // pending, downloading, completed, failed
	Progress    int              `json:"progress"`
	Error       string           `json:"error,omitempty"`
	CreatedAt   time.Time        `json:"created_at"`
	CompletedAt time.Time        `json:"completed_at,omitempty"`
	Files       []DownloadedFile `json:"files"`
}

// DownloadedFile 已下载文件
type DownloadedFile struct {
	Type     string `json:"type"` // video, audio, transcript
	FileName string `json:"file_name"`
	FilePath string `json:"file_path"`
	FileSize int64  `json:"file_size"`
}

// APIError API错误
type APIError struct {
	Code int    `json:"code"`
	Msg  string `json:"msg"`
}

func (e APIError) Error() string {
	return e.Msg
}
