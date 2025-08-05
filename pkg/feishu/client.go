package feishu

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	"zima-echo-app/pkg/config"
)

// Client 飞书API客户端
type Client struct {
	config          *config.AppConfig
	httpClient      *http.Client
	accessToken     string
	tokenExpiry     time.Time
	userAccessToken string
	userTokenExpiry time.Time
	mu              sync.RWMutex
}

// NewClient 创建新的飞书客户端
func NewClient(cfg *config.AppConfig) *Client {
	return &Client{
		config: cfg,
		httpClient: &http.Client{
			Timeout: 30 * time.Second,
		},
	}
}

// getAccessToken 获取访问令牌
func (c *Client) getAccessToken() (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	// 检查token是否还有效
	if c.accessToken != "" && time.Now().Before(c.tokenExpiry) {
		return c.accessToken, nil
	}

	feishuConfig := c.config.GetFeishuConfig()
	if feishuConfig.AppID == "" || feishuConfig.AppSecret == "" {
		return "", fmt.Errorf("飞书配置未设置")
	}

	// 请求新的token
	reqBody := map[string]string{
		"app_id":     feishuConfig.AppID,
		"app_secret": feishuConfig.AppSecret,
	}

	jsonData, err := json.Marshal(reqBody)
	if err != nil {
		return "", fmt.Errorf("序列化请求失败: %v", err)
	}

	// 修复API端点路径
	url := feishuConfig.BaseURL + "/open-apis/auth/v3/tenant_access_token/internal/"
	fmt.Printf("请求应用访问令牌 URL: %s\n", url)
	fmt.Printf("请求体: %s\n", string(jsonData))

	req, err := http.NewRequest("POST", url, bytes.NewBuffer(jsonData))
	if err != nil {
		return "", fmt.Errorf("创建请求失败: %v", err)
	}

	req.Header.Set("Content-Type", "application/json; charset=utf-8")
	req.Header.Set("User-Agent", "Feishu-Meeting-Downloader/1.0")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("请求访问令牌失败: %v", err)
	}
	defer resp.Body.Close()

	// 读取响应体用于调试
	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", fmt.Errorf("读取响应失败: %v", err)
	}

	fmt.Printf("应用访问令牌API响应状态码: %d\n", resp.StatusCode)
	fmt.Printf("应用访问令牌API响应: %s\n", string(respBody))

	// 检查HTTP状态码
	if resp.StatusCode == 404 {
		// 尝试不带尾部斜杠的URL
		url = feishuConfig.BaseURL + "/open-apis/auth/v3/tenant_access_token/internal"
		fmt.Printf("尝试备用URL: %s\n", url)
		
		req, err = http.NewRequest("POST", url, bytes.NewBuffer(jsonData))
		if err != nil {
			return "", fmt.Errorf("创建备用请求失败: %v", err)
		}
		
		req.Header.Set("Content-Type", "application/json; charset=utf-8")
		req.Header.Set("User-Agent", "Feishu-Meeting-Downloader/1.0")
		
		resp, err = c.httpClient.Do(req)
		if err != nil {
			return "", fmt.Errorf("备用请求访问令牌失败: %v", err)
		}
		defer resp.Body.Close()
		
		respBody, err = io.ReadAll(resp.Body)
		if err != nil {
			return "", fmt.Errorf("读取备用响应失败: %v", err)
		}
		
		fmt.Printf("备用URL响应状态码: %d\n", resp.StatusCode)
		fmt.Printf("备用URL响应: %s\n", string(respBody))
	}

	if resp.StatusCode != 200 {
		return "", fmt.Errorf("HTTP请求失败，状态码: %d, 响应: %s", resp.StatusCode, string(respBody))
	}

	var tokenResp AccessTokenResponse
	if err := json.Unmarshal(respBody, &tokenResp); err != nil {
		return "", fmt.Errorf("解析访问令牌响应失败: %v", err)
	}

	if tokenResp.Code != 0 {
		return "", fmt.Errorf("获取访问令牌失败，错误码: %d, 错误信息: %s", tokenResp.Code, tokenResp.Msg)
	}

	c.accessToken = tokenResp.TenantAccessToken
	c.tokenExpiry = time.Now().Add(time.Duration(tokenResp.Expire-300) * time.Second) // 提前5分钟过期

	return c.accessToken, nil
}

// makeRequest 发起API请求
func (c *Client) makeRequest(method, endpoint string, params url.Values, body interface{}) ([]byte, error) {
	token, err := c.getAccessToken()
	if err != nil {
		return nil, err
	}

	feishuConfig := c.config.GetFeishuConfig()
	reqURL := feishuConfig.BaseURL + endpoint

	if params != nil && len(params) > 0 {
		reqURL += "?" + params.Encode()
	}

	var reqBody io.Reader
	if body != nil {
		jsonData, err := json.Marshal(body)
		if err != nil {
			return nil, fmt.Errorf("序列化请求体失败: %v", err)
		}
		reqBody = bytes.NewBuffer(jsonData)
	}

	req, err := http.NewRequest(method, reqURL, reqBody)
	if err != nil {
		return nil, fmt.Errorf("创建请求失败: %v", err)
	}

	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("发起请求失败: %v", err)
	}
	defer resp.Body.Close()

	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("读取响应失败: %v", err)
	}

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("API请求失败，状态码: %d, 响应: %s", resp.StatusCode, string(respBody))
	}

	return respBody, nil
}

// makeRequestWithRetry 发起API请求，支持token重试
func (c *Client) makeRequestWithRetry(method, endpoint string, params url.Values, body interface{}) ([]byte, error) {
	// 首先尝试使用当前token
	respBody, err := c.makeRequest(method, endpoint, params, body)
	if err != nil {
		// 如果是token相关错误，尝试刷新token后重试
		if strings.Contains(err.Error(), "token") || strings.Contains(err.Error(), "unauthorized") || strings.Contains(err.Error(), "401") {
			fmt.Println("检测到token错误，尝试刷新token...")
			c.mu.Lock()
			c.accessToken = ""
			c.tokenExpiry = time.Time{}
			c.mu.Unlock()

			// 重新获取token并重试
			respBody, retryErr := c.makeRequest(method, endpoint, params, body)
			if retryErr != nil {
				return nil, fmt.Errorf("token重试后仍失败: %v (原错误: %v)", retryErr, err)
			}
			return respBody, nil
		}
		return nil, err
	}
	return respBody, nil
}

// makeUserRequest 发起需要用户授权的API请求（支持自动刷新令牌）
func (c *Client) makeUserRequest(method, endpoint string, params url.Values, body interface{}) ([]byte, error) {
	// 尝试使用当前令牌
	respBody, err := c.doUserRequest(method, endpoint, params, body)
	if err != nil {
		// 如果是401错误，尝试刷新令牌
		if strings.Contains(err.Error(), "401") || strings.Contains(err.Error(), "Unauthorized") {
			fmt.Println("用户令牌可能已过期，尝试刷新...")

			tokenResp, refreshErr := c.RefreshUserToken()
			if refreshErr != nil {
				return nil, fmt.Errorf("刷新用户令牌失败: %v", refreshErr)
			}

			// 更新配置中的令牌
			updateErr := c.config.UpdateUserTokens(
				tokenResp.Data.AccessToken,
				tokenResp.Data.RefreshToken,
				tokenResp.Data.ExpiresInDate,
				tokenResp.Data.RefreshExpiresInDate,
			)
			if updateErr != nil {
				fmt.Printf("更新令牌配置失败: %v\n", updateErr)
			}

			// 重新尝试请求
			respBody, err = c.doUserRequest(method, endpoint, params, body)
			if err != nil {
				return nil, fmt.Errorf("刷新令牌后请求仍然失败: %v", err)
			}
		} else {
			return nil, err
		}
	}

	return respBody, nil
}

// doUserRequest 执行用户授权的API请求
func (c *Client) doUserRequest(method, endpoint string, params url.Values, body interface{}) ([]byte, error) {
	feishuConfig := c.config.GetFeishuConfig()
	if feishuConfig.UserAccessToken == "" {
		return nil, fmt.Errorf("用户未授权")
	}

	reqURL := feishuConfig.BaseURL + endpoint

	if len(params) > 0 {
		reqURL += "?" + params.Encode()
	}

	var reqBody io.Reader
	if body != nil {
		jsonData, err := json.Marshal(body)
		if err != nil {
			return nil, fmt.Errorf("序列化请求体失败: %v", err)
		}
		reqBody = bytes.NewBuffer(jsonData)
	}

	req, err := http.NewRequest(method, reqURL, reqBody)
	if err != nil {
		return nil, fmt.Errorf("创建请求失败: %v", err)
	}

	req.Header.Set("Authorization", "Bearer "+feishuConfig.UserAccessToken)
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("发起请求失败: %v", err)
	}
	defer resp.Body.Close()

	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("读取响应失败: %v", err)
	}

	if resp.StatusCode == 401 {
		return nil, fmt.Errorf("401 Unauthorized - 用户令牌无效或已过期")
	}

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("API请求失败，状态码: %d, 响应: %s", resp.StatusCode, string(respBody))
	}

	return respBody, nil
}

// GetAuthURL 获取用户授权URL
func (c *Client) GetAuthURL(state string) string {
	feishuConfig := c.config.GetFeishuConfig()
	params := url.Values{}
	params.Set("app_id", feishuConfig.AppID)
	params.Set("redirect_uri", feishuConfig.RedirectURI)
	params.Set("response_type", "code")
	params.Set("scope", "calendar:calendar:readonly minutes:minutes:readonly minutes:minutes.media:export vc:record:readonly")
	params.Set("state", state)

	return feishuConfig.BaseURL + "/open-apis/authen/v1/authorize?" + params.Encode()
}

// ExchangeCodeForToken 用授权码换取用户访问令牌
func (c *Client) ExchangeCodeForToken(code string) (*UserAccessTokenResponse, error) {
	feishuConfig := c.config.GetFeishuConfig()

	// 首先获取app_access_token
	appToken, err := c.getAccessToken()
	if err != nil {
		return nil, fmt.Errorf("获取应用访问令牌失败: %v", err)
	}

	reqBody := map[string]string{
		"grant_type": "authorization_code",
		"code":       code,
	}

	jsonData, err := json.Marshal(reqBody)
	if err != nil {
		return nil, fmt.Errorf("序列化请求失败: %v", err)
	}

	url := feishuConfig.BaseURL + "/open-apis/authen/v1/oidc/access_token"
	fmt.Printf("请求用户访问令牌 URL: %s\n", url)
	fmt.Printf("请求体: %s\n", string(jsonData))

	req, err := http.NewRequest("POST", url, bytes.NewBuffer(jsonData))
	if err != nil {
		return nil, fmt.Errorf("创建请求失败: %v", err)
	}

	req.Header.Set("Authorization", "Bearer "+appToken)
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("请求用户访问令牌失败: %v", err)
	}
	defer resp.Body.Close()

	// 读取响应体用于调试
	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("读取响应失败: %v", err)
	}

	fmt.Printf("用户访问令牌API响应状态码: %d\n", resp.StatusCode)
	fmt.Printf("用户访问令牌API响应: %s\n", string(respBody))

	var tokenResp UserAccessTokenResponse
	if err := json.Unmarshal(respBody, &tokenResp); err != nil {
		return nil, fmt.Errorf("解析用户访问令牌响应失败: %v", err)
	}

	if tokenResp.Code != 0 {
		return nil, fmt.Errorf("获取用户访问令牌失败: %s", tokenResp.Msg)
	}

	return &tokenResp, nil
}

// RefreshUserToken 刷新用户访问令牌
func (c *Client) RefreshUserToken() (*UserAccessTokenResponse, error) {
	feishuConfig := c.config.GetFeishuConfig()

	if feishuConfig.RefreshToken == "" {
		return nil, fmt.Errorf("没有刷新令牌")
	}

	// 首先获取app_access_token
	appToken, err := c.getAccessToken()
	if err != nil {
		return nil, fmt.Errorf("获取应用访问令牌失败: %v", err)
	}

	reqBody := map[string]string{
		"grant_type":    "refresh_token",
		"refresh_token": feishuConfig.RefreshToken,
	}

	jsonData, err := json.Marshal(reqBody)
	if err != nil {
		return nil, fmt.Errorf("序列化请求失败: %v", err)
	}

	url := feishuConfig.BaseURL + "/open-apis/authen/v1/oidc/refresh_access_token"
	fmt.Printf("刷新用户访问令牌 URL: %s\n", url)

	req, err := http.NewRequest("POST", url, bytes.NewBuffer(jsonData))
	if err != nil {
		return nil, fmt.Errorf("创建请求失败: %v", err)
	}

	req.Header.Set("Authorization", "Bearer "+appToken)
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("刷新用户访问令牌失败: %v", err)
	}
	defer resp.Body.Close()

	// 读取响应体用于调试
	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("读取响应失败: %v", err)
	}

	fmt.Printf("刷新用户访问令牌API响应状态码: %d\n", resp.StatusCode)
	fmt.Printf("刷新用户访问令牌API响应: %s\n", string(respBody))

	var tokenResp UserAccessTokenResponse
	if err := json.Unmarshal(respBody, &tokenResp); err != nil {
		return nil, fmt.Errorf("解析刷新令牌响应失败: %v", err)
	}

	if tokenResp.Code != 0 {
		return nil, fmt.Errorf("刷新用户访问令牌失败: %s", tokenResp.Msg)
	}

	return &tokenResp, nil
}

// GetCalendars 获取日历列表（需要用户授权）
func (c *Client) GetCalendars() ([]Calendar, error) {
	feishuConfig := c.config.GetFeishuConfig()
	if feishuConfig.UserAccessToken == "" {
		return nil, fmt.Errorf("用户未授权，请先进行授权")
	}

	params := url.Values{}
	params.Set("page_size", "50")

	respBody, err := c.makeUserRequest("GET", "/open-apis/calendar/v4/calendars", params, nil)
	if err != nil {
		return nil, err
	}

	// 添加调试日志
	fmt.Printf("日历API响应: %s\n", string(respBody))

	var resp CalendarListResponse
	if err := json.Unmarshal(respBody, &resp); err != nil {
		return nil, fmt.Errorf("解析日历列表响应失败: %v", err)
	}

	// 添加调试日志
	fmt.Printf("解析后的响应: Code=%d, Msg=%s, CalendarList数量=%d\n", resp.Code, resp.Msg, len(resp.Data.CalendarList))

	if resp.Code != 0 {
		return nil, fmt.Errorf("获取日历列表失败: %s", resp.Msg)
	}

	return resp.Data.CalendarList, nil
}

// GetCalendarEvents 获取指定日历的事件列表
func (c *Client) GetCalendarEvents(calendarID string, startTime, endTime time.Time) ([]CalendarEvent, error) {
	params := url.Values{}
	// 使用Unix时间戳格式（秒级）
	params.Set("start_time", fmt.Sprintf("%d", startTime.Unix()))
	params.Set("end_time", fmt.Sprintf("%d", endTime.Unix()))
	params.Set("page_size", "50")
	// 尝试获取更多字段，包括会议相关信息
	params.Set("need_attendee", "true")
	params.Set("need_meeting_settings", "true")

	endpoint := fmt.Sprintf("/open-apis/calendar/v4/calendars/%s/events", calendarID)
	respBody, err := c.makeUserRequest("GET", endpoint, params, nil)
	if err != nil {
		return nil, err
	}

	// 添加调试日志
	fmt.Printf("日历事件API响应: %s\n", string(respBody))

	var resp CalendarEventListResponse
	if err := json.Unmarshal(respBody, &resp); err != nil {
		return nil, fmt.Errorf("解析日历事件响应失败: %v", err)
	}

	if resp.Code != 0 {
		return nil, fmt.Errorf("获取日历事件失败: %s", resp.Msg)
	}

	return resp.Data.Items, nil
}

// GetMeetingsByNo 根据会议号获取会议列表
func (c *Client) GetMeetingsByNo(meetingNo string, startTime, endTime time.Time) ([]Meeting, error) {
	// 使用传入的时间范围

	params := url.Values{}
	params.Set("meeting_no", meetingNo)
	params.Set("page_size", "20")
	params.Set("start_time", fmt.Sprintf("%d", startTime.Unix()))
	params.Set("end_time", fmt.Sprintf("%d", endTime.Unix()))

	fmt.Printf("请求会议详情，会议号: %s, 时间范围: %s 到 %s\n",
		meetingNo, startTime.Format("2006-01-02"), endTime.Format("2006-01-02"))

	// 尝试多次请求，包括token重试
	var lastErr error
	for attempt := 1; attempt <= 3; attempt++ {
		fmt.Printf("第 %d 次尝试获取会议详情\n", attempt)

		respBody, err := c.makeRequestWithRetry("GET", "/open-apis/vc/v1/meetings/list_by_no", params, nil)
		if err != nil {
			lastErr = err
			fmt.Printf("请求失败: %v\n", err)
			if attempt < 3 {
				fmt.Println("等待1秒后重试...")
				time.Sleep(time.Second)
				continue
			}
			return nil, fmt.Errorf("获取会议详情失败，已重试%d次: %v", attempt, err)
		}

		fmt.Printf("API响应: %s\n", string(respBody))

		var resp MeetingListResponse
		if err := json.Unmarshal(respBody, &resp); err != nil {
			lastErr = fmt.Errorf("解析会议列表响应失败: %v", err)
			fmt.Printf("JSON解析失败: %v\n", lastErr)
			if attempt < 3 {
				continue
			}
			return nil, lastErr
		}

		if resp.Code != 0 {
			lastErr = fmt.Errorf("API返回错误，代码: %d, 消息: %s", resp.Code, resp.Msg)
			fmt.Printf("API错误: %v\n", lastErr)
			if attempt < 3 {
				continue
			}
			return nil, lastErr
		}

		fmt.Printf("成功获取会议列表，找到 %d 个会议\n", len(resp.Data.MeetingBriefs))

		// 将MeetingBrief转换为Meeting
		var meetings []Meeting
		for _, brief := range resp.Data.MeetingBriefs {
			meeting := Meeting{
				ID:        brief.ID,
				MeetingNo: brief.MeetingNo,
				Topic:     brief.Topic,
				StartTime: time.Now(), // API没有返回时间，使用当前时间
				EndTime:   time.Now(),
			}
			meetings = append(meetings, meeting)
		}

		return meetings, nil
	}

	return nil, lastErr
}

// GetMeetingRecording 获取会议录制文件
func (c *Client) GetMeetingRecording(meetingID string) (*RecordingFile, error) {
	endpoint := fmt.Sprintf("/open-apis/vc/v1/meetings/%s/recording", meetingID)

	fmt.Printf("获取会议录制文件，会议ID: %s\n", meetingID)
	fmt.Printf("使用用户权限请求录制文件API\n")
	
	respBody, err := c.makeUserRequest("GET", endpoint, nil, nil)
	if err != nil {
		fmt.Printf("获取录制文件API请求失败: %v\n", err)
		return nil, err
	}

	fmt.Printf("录制文件API响应: %s\n", string(respBody))

	var resp MeetingRecordingResponse
	if err := json.Unmarshal(respBody, &resp); err != nil {
		return nil, fmt.Errorf("解析录制文件响应失败: %v", err)
	}

	if resp.Code != 0 {
		return nil, fmt.Errorf("获取录制文件失败，错误码: %d, 错误信息: %s", resp.Code, resp.Msg)
	}

	fmt.Printf("录制文件URL: %s\n", resp.Data.Recording.URL)
	return &resp.Data.Recording, nil
}

// GetMinuteMedia 获取妙记媒体文件（需要用户权限）
func (c *Client) GetMinuteMedia(minuteToken string) (*MinuteMedia, error) {
	endpoint := fmt.Sprintf("/open-apis/minutes/v1/minutes/%s/media", minuteToken)

	fmt.Printf("获取妙记媒体文件，minuteToken: %s\n", minuteToken)
	fmt.Printf("请求URL: %s%s\n", c.config.Feishu.BaseURL, endpoint)

	respBody, err := c.makeUserRequest("GET", endpoint, nil, nil)
	if err != nil {
		fmt.Printf("获取妙记媒体API请求失败: %v\n", err)
		return nil, err
	}

	fmt.Printf("妙记媒体API原始响应: %s\n", string(respBody))
	fmt.Printf("响应长度: %d 字节\n", len(respBody))

	// 首先尝试解析为通用的JSON对象来查看结构
	var rawResp map[string]interface{}
	if err := json.Unmarshal(respBody, &rawResp); err != nil {
		fmt.Printf("解析为通用JSON失败: %v\n", err)
		return nil, fmt.Errorf("解析妙记媒体响应失败: %v", err)
	}

	fmt.Printf("解析后的通用JSON结构:\n")
	for key, value := range rawResp {
		fmt.Printf("  %s: %v (类型: %T)\n", key, value, value)
	}

	// 检查data字段
	if dataField, exists := rawResp["data"]; exists {
		fmt.Printf("data字段内容: %v (类型: %T)\n", dataField, dataField)
		if dataMap, ok := dataField.(map[string]interface{}); ok {
			for key, value := range dataMap {
				fmt.Printf("  data.%s: %v (类型: %T)\n", key, value, value)
			}
			
			// 检查media字段
			if mediaField, exists := dataMap["media"]; exists {
				fmt.Printf("media字段内容: %v (类型: %T)\n", mediaField, mediaField)
				if mediaMap, ok := mediaField.(map[string]interface{}); ok {
					for key, value := range mediaMap {
						fmt.Printf("    media.%s: %v (类型: %T)\n", key, value, value)
					}
				}
			} else {
				fmt.Printf("警告: data字段中没有找到media字段\n")
			}
		}
	} else {
		fmt.Printf("警告: 响应中没有找到data字段\n")
	}

	// 检查基本响应结构
	var basicResp struct {
		Code int    `json:"code"`
		Msg  string `json:"msg"`
	}
	if err := json.Unmarshal(respBody, &basicResp); err != nil {
		fmt.Printf("解析基本响应失败: %v\n", err)
		return nil, fmt.Errorf("解析妙记媒体响应失败: %v", err)
	}

	fmt.Printf("解析后的基本响应:\n")
	fmt.Printf("  Code: %d\n", basicResp.Code)
	fmt.Printf("  Msg: %s\n", basicResp.Msg)

	if basicResp.Code != 0 {
		fmt.Printf("API返回错误，错误码: %d, 错误信息: %s\n", basicResp.Code, basicResp.Msg)
		return nil, fmt.Errorf("获取妙记媒体失败，错误码: %d, 错误信息: %s", basicResp.Code, basicResp.Msg)
	}

	// 手动解析data字段，处理字段名称不匹配的问题
	var media MinuteMedia
	if dataField, exists := rawResp["data"]; exists {
		if dataMap, ok := dataField.(map[string]interface{}); ok {
			// 检查是否直接包含download_url字段（新的API响应格式）
			if downloadURL, exists := dataMap["download_url"]; exists {
				if urlStr, ok := downloadURL.(string); ok {
					media.URL = strings.TrimSpace(urlStr) // 去除可能的空格
					fmt.Printf("从data.download_url获取到URL: '%s'\n", media.URL)
				}
			}
			
			// 检查是否有media字段（旧的API响应格式）
			if mediaField, exists := dataMap["media"]; exists {
				if mediaMap, ok := mediaField.(map[string]interface{}); ok {
					// 解析media字段中的各个属性
					if mediaID, exists := mediaMap["media_id"]; exists {
						if idStr, ok := mediaID.(string); ok {
							media.MediaID = idStr
						}
					}
					if mediaType, exists := mediaMap["media_type"]; exists {
						if typeStr, ok := mediaType.(string); ok {
							media.MediaType = typeStr
						}
					}
					if url, exists := mediaMap["url"]; exists {
						if urlStr, ok := url.(string); ok {
							media.URL = urlStr
						}
					}
					if duration, exists := mediaMap["duration"]; exists {
						if durStr, ok := duration.(string); ok {
							media.Duration = durStr
						}
					}
					if fileSize, exists := mediaMap["file_size"]; exists {
						if size, ok := fileSize.(float64); ok {
							media.FileSize = int64(size)
						}
					}
				}
			}
		}
	}

	// 详细调试媒体信息
	fmt.Printf("妙记媒体详细信息:\n")
	fmt.Printf("  MediaID: '%s' (长度: %d)\n", media.MediaID, len(media.MediaID))
	fmt.Printf("  MediaType: '%s' (长度: %d)\n", media.MediaType, len(media.MediaType))
	fmt.Printf("  URL: '%s' (长度: %d)\n", media.URL, len(media.URL))
	fmt.Printf("  Duration: '%s' (长度: %d)\n", media.Duration, len(media.Duration))
	fmt.Printf("  FileSize: %d\n", media.FileSize)

	// 检查URL是否为空
	if media.URL == "" {
		// 尝试使用备用方法获取下载链接
		fmt.Printf("警告: 媒体URL为空，尝试使用备用方法...\n")
		
		// 如果有MediaID，尝试通过其他API获取下载链接
		if media.MediaID != "" {
			fmt.Printf("尝试通过MediaID获取下载链接: %s\n", media.MediaID)
			downloadURL, err := c.getMediaDownloadURL(media.MediaID)
			if err != nil {
				fmt.Printf("备用方法也失败: %v\n", err)
				return nil, fmt.Errorf("媒体文件URL为空，且备用方法失败: %v", err)
			}
			media.URL = downloadURL
			fmt.Printf("通过备用方法获取到URL: %s\n", downloadURL)
		} else {
			fmt.Printf("错误: MediaID也为空，无法使用备用方法\n")
			return nil, fmt.Errorf("媒体文件URL为空，且MediaID也为空，无法获取下载链接")
		}
	}

	fmt.Printf("最终妙记媒体URL: %s, 类型: %s\n", media.URL, media.MediaType)
	return &media, nil
}

// GetMinuteTranscript 获取妙记文字转录（需要用户权限）
func (c *Client) GetMinuteTranscript(minuteToken string) (*MinuteTranscript, error) {
	endpoint := fmt.Sprintf("/open-apis/minutes/v1/minutes/%s/transcript", minuteToken)

	respBody, err := c.makeUserRequest("GET", endpoint, nil, nil)
	if err != nil {
		return nil, err
	}

	var resp MinuteTranscriptResponse
	if err := json.Unmarshal(respBody, &resp); err != nil {
		return nil, fmt.Errorf("解析妙记转录响应失败: %v", err)
	}

	if resp.Code != 0 {
		return nil, fmt.Errorf("获取妙记转录失败: %s", resp.Msg)
	}

	return &resp.Data.Transcript, nil
}

// getMediaDownloadURL 通过MediaID获取下载链接（备用方法）
func (c *Client) getMediaDownloadURL(mediaID string) (string, error) {
	// 尝试通过drive API获取下载链接
	endpoint := fmt.Sprintf("/open-apis/drive/v1/medias/%s/download_url", mediaID)
	
	respBody, err := c.makeUserRequest("GET", endpoint, nil, nil)
	if err != nil {
		return "", fmt.Errorf("获取媒体下载链接失败: %v", err)
	}
	
	var resp struct {
		Code int    `json:"code"`
		Msg  string `json:"msg"`
		Data struct {
			DownloadURL string `json:"download_url"`
		} `json:"data"`
	}
	
	if err := json.Unmarshal(respBody, &resp); err != nil {
		return "", fmt.Errorf("解析下载链接响应失败: %v", err)
	}
	
	if resp.Code != 0 {
		return "", fmt.Errorf("获取下载链接失败，错误码: %d, 错误信息: %s", resp.Code, resp.Msg)
	}
	
	return resp.Data.DownloadURL, nil
}

// ExtractMinuteToken 从URL中提取minute_token
func ExtractMinuteToken(recordingURL string) string {
	// URL格式: https://meetings.feishu.cn/minutes/obcnke81ij8y7afwx37wwtwn
	parts := strings.Split(recordingURL, "/")
	if len(parts) > 0 {
		return parts[len(parts)-1]
	}
	return ""
}

// ListAllMeetings 获取所有会议（分页）
func (c *Client) ListAllMeetings() ([]MeetingBrief, error) {
	var allMeetings []MeetingBrief
	pageToken := ""
	for {
		params := url.Values{}
		params.Set("page_size", "50")
		if pageToken != "" {
			params.Set("page_token", pageToken)
		}
		respBody, err := c.makeRequest("GET", "/open-apis/vc/v1/meetings/list_by_no", params, nil)
		if err != nil {
			return nil, err
		}
		var resp struct {
			Code int    `json:"code"`
			Msg  string `json:"msg"`
			Data struct {
				MeetingBriefs []MeetingBrief `json:"meeting_briefs"`
				HasMore       bool           `json:"has_more"`
				PageToken     string         `json:"page_token"`
			} `json:"data"`
		}
		if err := json.Unmarshal(respBody, &resp); err != nil {
			return nil, fmt.Errorf("解析会议列表响应失败: %v", err)
		}
		if resp.Code != 0 {
			return nil, fmt.Errorf("获取会议列表失败: %s", resp.Msg)
		}
		allMeetings = append(allMeetings, resp.Data.MeetingBriefs...)
		if !resp.Data.HasMore || resp.Data.PageToken == "" {
			break
		}
		pageToken = resp.Data.PageToken
	}
	return allMeetings, nil
}

// DownloadFile 下载文件到本地
func DownloadFile(url, filePath string) error {
	resp, err := http.Get(url)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("下载失败，状态码: %d", resp.StatusCode)
	}
	out, err := os.Create(filePath)
	if err != nil {
		return err
	}
	defer out.Close()
	_, err = io.Copy(out, resp.Body)
	return err
}

// DownloadAllMeetingRecordings 下载所有会议录制文件
func (c *Client) DownloadAllMeetingRecordings(downloadDir string) error {
	meetings, err := c.ListAllMeetings()
	if err != nil {
		return err
	}
	for _, m := range meetings {
		recording, err := c.GetMeetingRecording(m.ID)
		if err != nil {
			fmt.Printf("获取会议录制失败: %s, 跳过\n", m.ID)
			continue
		}
		if recording == nil || recording.URL == "" {
			fmt.Printf("会议无录制: %s, 跳过\n", m.ID)
			continue
		}
		minuteToken := ExtractMinuteToken(recording.URL)
		media, err := c.GetMinuteMedia(minuteToken)
		if err != nil {
			fmt.Printf("获取媒体下载地址失败: %s, 跳过\n", m.ID)
			continue
		}
		if media == nil || media.URL == "" {
			fmt.Printf("无下载地址: %s, 跳过\n", m.ID)
			continue
		}
		filePath := fmt.Sprintf("%s/%s.mp4", downloadDir, m.ID)
		err = DownloadFile(media.URL, filePath)
		if err != nil {
			fmt.Printf("下载失败: %s, 跳过\n", m.ID)
			continue
		}
		fmt.Printf("下载完成: %s\n", filePath)
	}
	return nil
}
