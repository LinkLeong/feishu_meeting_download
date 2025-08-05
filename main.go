package main

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"html/template"
	"io"
	"log"
	"net/http"
	"sort"
	"sync"
	"time"

	"github.com/labstack/echo/v4"
	"github.com/labstack/echo/v4/middleware"

	"zima-echo-app/pkg/config"
	"zima-echo-app/pkg/download"
	"zima-echo-app/pkg/feishu"
	"zima-echo-app/pkg/notification"
)

// 模板渲染器
type TemplateRenderer struct {
	templates *template.Template
}

func (t *TemplateRenderer) Render(w io.Writer, name string, data interface{}, c echo.Context) error {
	return t.templates.ExecuteTemplate(w, name, data)
}

// 页面数据结构
type PageData struct {
	Title       string
	CurrentPage string
	Config      *config.AppConfig
	Meetings    []feishu.Meeting
	Events      []feishu.CalendarEvent
	Tasks       []*feishu.DownloadTask
	Error       string
	Success     string
	CurrentDate string
}

// 应用实例
type App struct {
	config       *config.AppConfig
	feishuClient *feishu.Client
	downloader   *download.Downloader
	notification *notification.NotificationService
}

// 全局应用实例
var (
	app *App
	mu  sync.Mutex
)

func main() {
	// 初始化应用
	initApp()

	// 创建 Echo 实例
	e := echo.New()

	// 中间件
	e.Use(middleware.Logger())
	e.Use(middleware.Recover())
	e.Use(middleware.CORS())

	// 静态文件服务
	e.Static("/static", "static")

	// 模板渲染器
	renderer := &TemplateRenderer{
		templates: template.Must(template.ParseGlob("templates/*.html")),
	}
	e.Renderer = renderer

	// 路由
	e.GET("/", homeHandler)
	e.GET("/auth", authHandler)
	e.GET("/auth/callback", authCallbackHandler)
	e.POST("/auth/logout", logoutHandler)
	e.GET("/config", configHandler)
	e.POST("/config", saveConfigHandler)
	e.POST("/test-connection", testConnectionHandler)
	e.GET("/calendars", calendarsHandler)
	e.POST("/select-calendar", selectCalendarHandler)
	e.GET("/meetings", meetingsHandler)
	e.GET("/api/meetings/data", meetingsDataHandler)
	e.GET("/api/meetings/permission/:meetingNo", checkMeetingPermissionHandler)
	e.POST("/api/test-notification", testNotificationHandler)
	e.POST("/download", downloadHandler)
	e.GET("/tasks", tasksHandler)
	e.DELETE("/tasks/:id", deleteTaskHandler)
	e.POST("/tasks/:id/cancel", cancelTaskHandler)
	e.POST("/tasks/:id/start", startTaskHandler)
	e.GET("/api/meetings/download_status", getDownloadStatusHandler)
	http.HandleFunc("/api/meetings/list", ListMeetingsHandler)
	http.HandleFunc("/api/meetings/download_all", DownloadAllMeetingsHandler)
	http.HandleFunc("/api/meetings/download_selected", DownloadSelectedMeetingsHandler)

	// 启动Token保活定时任务
	go startTokenKeepAlive()

	// 启动自动下载定时任务
	go startAutoDownload()

	// 启动服务器
	e.Logger.Fatal(e.Start(":8080"))
}

// 初始化应用
func initApp() {
	cfg := config.GetConfig()
	feishuClient := feishu.NewClient(cfg)
	notificationService := notification.NewNotificationService(cfg)
	downloader := download.NewDownloader(cfg, feishuClient, notificationService)

	app = &App{
		config:       cfg,
		feishuClient: feishuClient,
		downloader:   downloader,
		notification: notificationService,
	}
}

// 首页处理器
func homeHandler(c echo.Context) error {
	data := PageData{
		Title:       "飞书会议下载器",
		CurrentPage: "home",
		Config:      app.config,
		Error:       c.QueryParam("error"),
		Success:     c.QueryParam("success"),
	}

	return c.Render(http.StatusOK, "base.html", data)
}

// 配置页面处理器
func configHandler(c echo.Context) error {
	data := PageData{
		Title:       "配置管理",
		CurrentPage: "config",
		Config:      app.config,
	}

	return c.Render(http.StatusOK, "base.html", data)
}

// 保存配置处理器
func saveConfigHandler(c echo.Context) error {
	appID := c.FormValue("app_id")
	appSecret := c.FormValue("app_secret")
	downloadPath := c.FormValue("download_path")
	autoDownload := c.FormValue("auto_download") == "on"
	interval := c.FormValue("interval")

	// 通知配置
	enableNotification := c.FormValue("enable_notification") == "on"
	webhookURL := c.FormValue("webhook_url")
	notifyOnSuccess := c.FormValue("notify_on_success") == "on"
	notifyOnFailure := c.FormValue("notify_on_failure") == "on"

	data := PageData{
		Title:       "配置管理",
		CurrentPage: "config",
		Config:      app.config,
	}

	// 更新飞书配置
	if err := app.config.UpdateFeishuConfig(appID, appSecret); err != nil {
		data.Error = err.Error()
		return c.Render(http.StatusOK, "base.html", data)
	}

	// 更新下载配置
	if err := app.config.UpdateDownloadConfig(downloadPath, autoDownload, interval); err != nil {
		data.Error = err.Error()
		return c.Render(http.StatusOK, "base.html", data)
	}

	// 更新通知配置
	if err := app.config.UpdateNotificationConfig(enableNotification, webhookURL, notifyOnSuccess, notifyOnFailure); err != nil {
		data.Error = err.Error()
		return c.Render(http.StatusOK, "base.html", data)
	}

	data.Success = "配置保存成功"
	return c.Render(http.StatusOK, "base.html", data)
}

// 会议列表处理器
func meetingsHandler(c echo.Context) error {
	// 获取日期参数
	dateStr := c.QueryParam("date")
	if dateStr == "" {
		dateStr = time.Now().Format("2006-01-02")
	}

	data := PageData{
		Title:       "会议列表",
		CurrentPage: "meetings",
		Config:      app.config,
		CurrentDate: dateStr,
	}

	// 先返回页面框架，数据通过AJAX异步加载
	return c.Render(http.StatusOK, "base.html", data)
}

// 异步获取会议数据的API
func meetingsDataHandler(c echo.Context) error {
	// 获取日期参数
	dateStr := c.QueryParam("date")
	
	if !app.config.IsConfigured() {
		return c.JSON(http.StatusBadRequest, map[string]interface{}{
			"success": false,
			"error":   "请先配置飞书应用信息",
		})
	}

	if !app.config.IsUserAuthorized() {
		return c.JSON(http.StatusBadRequest, map[string]interface{}{
			"success": false,
			"error":   "请先进行用户授权",
		})
	}

	var startTime, endTime time.Time
	
	if dateStr == "" {
		// 默认情况：查询今天的0点到24点
		now := time.Now()
		startTime = time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
		endTime = time.Date(now.Year(), now.Month(), now.Day(), 23, 59, 59, 999999999, now.Location())
		fmt.Printf("查询日历事件，默认日期: %s\n", now.Format("2006-01-02"))
	} else {
		// 选择了特定日期：查询该日期的零点到24点
		date, err := time.Parse("2006-01-02", dateStr)
		if err != nil {
			return c.JSON(http.StatusBadRequest, map[string]interface{}{
				"success": false,
				"error":   "日期格式错误",
			})
		}
		startTime = time.Date(date.Year(), date.Month(), date.Day(), 0, 0, 0, 0, date.Location())
		endTime = time.Date(date.Year(), date.Month(), date.Day(), 23, 59, 59, 999999999, date.Location())
		fmt.Printf("查询日历事件，选定日期: %s\n", date.Format("2006-01-02"))
	}

	// 检查是否配置了日历ID
	feishuConfig := app.config.GetFeishuConfig()
	if feishuConfig.CalendarID == "" {
		return c.JSON(http.StatusBadRequest, map[string]interface{}{
			"success": false,
			"error":   "请先选择日历",
		})
	}

	fmt.Printf("查询日历事件，日历ID: %s\n", feishuConfig.CalendarID)

	events, err := app.feishuClient.GetCalendarEvents(feishuConfig.CalendarID, startTime, endTime)
	if err != nil {
		return c.JSON(http.StatusInternalServerError, map[string]interface{}{
			"success": false,
			"error":   "获取日历事件失败: " + err.Error(),
		})
	}

	// 尝试获取会议详细信息
	var meetings []feishu.Meeting
	for _, event := range events {
		meetingNo := event.GetMeetingNo()
		if meetingNo != "" {
			fmt.Printf("发现会议号: %s，尝试获取会议详情\n", meetingNo)
			meetingList, err := app.feishuClient.GetMeetingsByNo(meetingNo, startTime, endTime)
			if err == nil && len(meetingList) > 0 {
				// 直接添加会议，因为API已经按时间范围过滤了
				// 同时使用事件的时间信息来设置会议时间
				for _, meeting := range meetingList {
					// 使用对应事件的时间信息
					if startTime, err := event.StartTime.ToTime(); err == nil {
						meeting.StartTime = startTime
					}
					if endTime, err := event.EndTime.ToTime(); err == nil {
						meeting.EndTime = endTime
					}
					meetings = append(meetings, meeting)
				}
			} else {
				fmt.Printf("获取会议详情失败: %v\n", err)
			}
		}
	}

	// 按开始时间倒序排列会议
	sort.Slice(meetings, func(i, j int) bool {
		return meetings[i].StartTime.After(meetings[j].StartTime)
	})

	// 按开始时间倒序排列事件
	sort.Slice(events, func(i, j int) bool {
		return events[i].StartTime.Timestamp > events[j].StartTime.Timestamp
	})

	// 返回JSON数据
	return c.JSON(http.StatusOK, map[string]interface{}{
		"success":  true,
		"meetings": meetings,
		"events":   events,
	})
}

// checkMeetingPermissionHandler 检查会议下载权限
func checkMeetingPermissionHandler(c echo.Context) error {
	meetingNo := c.Param("meetingNo")
	if meetingNo == "" {
		return c.JSON(http.StatusBadRequest, map[string]interface{}{
			"success": false,
			"error":   "会议号不能为空",
		})
	}

	if !app.config.IsConfigured() || !app.config.IsUserAuthorized() {
		return c.JSON(http.StatusBadRequest, map[string]interface{}{
			"success":    false,
			"error":      "应用未配置或用户未授权",
			"permission": "no_auth",
		})
	}

	// 尝试获取会议信息
	// 使用较宽的时间范围来查找会议
	now := time.Now()
	startTime := now.AddDate(0, 0, -30) // 30天前
	endTime := now.AddDate(0, 0, 7)     // 7天后
	meetings, err := app.feishuClient.GetMeetingsByNo(meetingNo, startTime, endTime)
	if err != nil {
		return c.JSON(http.StatusOK, map[string]interface{}{
			"success":    true,
			"permission": "no_meeting",
			"message":    "未找到会议信息",
		})
	}

	if len(meetings) == 0 {
		return c.JSON(http.StatusOK, map[string]interface{}{
			"success":    true,
			"permission": "no_meeting",
			"message":    "未找到会议信息",
		})
	}

	meeting := meetings[0]

	// 尝试获取录制文件
	recording, err := app.feishuClient.GetMeetingRecording(meeting.ID)
	if err != nil {
		return c.JSON(http.StatusOK, map[string]interface{}{
			"success":    true,
			"permission": "no_recording",
			"message":    "无录制文件或无权限访问",
		})
	}

	if recording.URL == "" {
		return c.JSON(http.StatusOK, map[string]interface{}{
			"success":    true,
			"permission": "no_recording",
			"message":    "会议无录制文件",
		})
	}

	// 尝试获取妙记媒体文件
	minuteToken := feishu.ExtractMinuteToken(recording.URL)
	if minuteToken == "" {
		return c.JSON(http.StatusOK, map[string]interface{}{
			"success":    true,
			"permission": "no_media",
			"message":    "无法提取妙记令牌",
		})
	}

	media, err := app.feishuClient.GetMinuteMedia(minuteToken)
	if err != nil {
		return c.JSON(http.StatusOK, map[string]interface{}{
			"success":    true,
			"permission": "no_permission",
			"message":    "无权限下载媒体文件",
		})
	}

	if media == nil || media.URL == "" {
		return c.JSON(http.StatusOK, map[string]interface{}{
			"success":    true,
			"permission": "no_media",
			"message":    "媒体文件不可用",
		})
	}

	// 检查是否可以获取转录
	canDownloadTranscript := true
	_, err = app.feishuClient.GetMinuteTranscript(minuteToken)
	if err != nil {
		canDownloadTranscript = false
	}

	return c.JSON(http.StatusOK, map[string]interface{}{
		"success":                 true,
		"permission":              "has_permission",
		"message":                 "有下载权限",
		"can_download_media":      true,
		"can_download_transcript": canDownloadTranscript,
		"media_type":              media.MediaType,
	})
}



// 下载处理器
func downloadHandler(c echo.Context) error {
	meetingNo := c.FormValue("meeting_id") // 实际上是会议号
	if meetingNo == "" {
		return c.JSON(http.StatusBadRequest, map[string]string{"error": "会议号不能为空"})
	}

	log.Printf("开始下载会议，会议号: %s", meetingNo)

	// 通过会议号获取会议信息
	// 使用较宽的时间范围来查找会议
	now := time.Now()
	startTime := now.AddDate(0, 0, -30) // 30天前
	endTime := now.AddDate(0, 0, 7)     // 7天后
	meetings, err := app.feishuClient.GetMeetingsByNo(meetingNo, startTime, endTime)
	if err != nil {
		log.Printf("获取会议信息失败 (会议号: %s): %v", meetingNo, err)
		return c.JSON(http.StatusInternalServerError, map[string]string{"error": fmt.Sprintf("获取会议信息失败: %v", err)})
	}

	if len(meetings) == 0 {
		log.Printf("未找到会议 (会议号: %s)", meetingNo)
		return c.JSON(http.StatusNotFound, map[string]string{"error": "未找到对应的会议"})
	}

	// 使用第一个会议（通常会议号对应唯一会议）
	meeting := meetings[0]
	log.Printf("找到会议: %s (ID: %s)", meeting.Topic, meeting.ID)

	// 创建下载任务
	task := app.downloader.CreateDownloadTask(meeting)
	log.Printf("创建下载任务: %s", task.ID)

	// 开始下载
	if err := app.downloader.StartDownload(task.ID); err != nil {
		log.Printf("启动下载任务失败: %v", err)
		return c.JSON(http.StatusInternalServerError, map[string]string{"error": err.Error()})
	}

	log.Printf("下载任务已启动: %s", task.ID)
	return c.JSON(http.StatusOK, map[string]string{"task_id": task.ID, "status": "started"})
}

// 任务列表处理器
func tasksHandler(c echo.Context) error {
	tasks := app.downloader.GetAllTasks()
	log.Printf("任务列表页面: 找到 %d 个任务", len(tasks))

	for i, task := range tasks {
		log.Printf("任务 %d: ID=%s, Status=%s, Topic=%s", i+1, task.ID, task.Status, task.Topic)
	}

	data := PageData{
		Title:       "下载任务",
		CurrentPage: "tasks",
		Config:      app.config,
		Tasks:       tasks,
	}

	return c.Render(http.StatusOK, "base.html", data)
}

// 测试连接处理器
func testConnectionHandler(c echo.Context) error {
	// 检查是否已配置
	if !app.config.IsConfigured() {
		return c.JSON(http.StatusBadRequest, map[string]interface{}{
			"success": false,
			"error":   "请先配置飞书应用信息",
		})
	}

	// 检查是否已授权
	if !app.config.IsUserAuthorized() {
		return c.JSON(http.StatusOK, map[string]interface{}{
			"success": false,
			"error":   "请先进行用户授权",
		})
	}

	// 尝试获取日历列表来测试连接
	calendars, err := app.feishuClient.GetCalendars()
	if err != nil {
		return c.JSON(http.StatusOK, map[string]interface{}{
			"success": false,
			"error":   err.Error(),
		})
	}

	return c.JSON(http.StatusOK, map[string]interface{}{
		"success":   true,
		"message":   "连接测试成功",
		"calendars": calendars,
	})
}

// 测试通知处理器
func testNotificationHandler(c echo.Context) error {
	err := app.notification.TestNotification()
	if err != nil {
		return c.JSON(http.StatusOK, map[string]interface{}{
			"success": false,
			"error":   err.Error(),
		})
	}

	return c.JSON(http.StatusOK, map[string]interface{}{
		"success": true,
		"message": "通知测试成功",
	})
}

// 日历列表处理器
func calendarsHandler(c echo.Context) error {
	if !app.config.IsConfigured() {
		return c.JSON(http.StatusBadRequest, map[string]interface{}{
			"success": false,
			"error":   "请先配置飞书应用信息",
		})
	}

	calendars, err := app.feishuClient.GetCalendars()
	if err != nil {
		return c.JSON(http.StatusOK, map[string]interface{}{
			"success": false,
			"error":   err.Error(),
		})
	}

	return c.JSON(http.StatusOK, map[string]interface{}{
		"success":   true,
		"calendars": calendars,
	})
}

// 选择日历处理器
func selectCalendarHandler(c echo.Context) error {
	calendarID := c.FormValue("calendar_id")
	fmt.Printf("选择日历请求: calendar_id=%s\n", calendarID)

	if calendarID == "" {
		return c.JSON(http.StatusBadRequest, map[string]interface{}{
			"success": false,
			"error":   "日历ID不能为空",
		})
	}

	if err := app.config.UpdateCalendarID(calendarID); err != nil {
		fmt.Printf("更新日历ID失败: %v\n", err)
		return c.JSON(http.StatusOK, map[string]interface{}{
			"success": false,
			"error":   err.Error(),
		})
	}

	fmt.Printf("日历选择成功: %s\n", calendarID)
	return c.JSON(http.StatusOK, map[string]interface{}{
		"success": true,
		"message": "日历选择成功",
	})
}

// 生成随机状态字符串
func generateState() string {
	bytes := make([]byte, 16)
	rand.Read(bytes)
	return hex.EncodeToString(bytes)
}

// 用户授权处理器
func authHandler(c echo.Context) error {
	if !app.config.IsConfigured() {
		return c.Redirect(http.StatusFound, "/config?error=请先配置飞书应用信息")
	}

	state := generateState()
	// 在实际应用中，应该将state存储在session中进行验证
	authURL := app.feishuClient.GetAuthURL(state)
	return c.Redirect(http.StatusFound, authURL)
}

// 授权回调处理器
func authCallbackHandler(c echo.Context) error {
	code := c.QueryParam("code")
	// state := c.QueryParam("state") // TODO: 在实际应用中应该验证state参数
	errorParam := c.QueryParam("error")

	if errorParam != "" {
		return c.Redirect(http.StatusFound, "/?error=用户取消授权")
	}

	if code == "" {
		return c.Redirect(http.StatusFound, "/?error=授权失败，未获取到授权码")
	}

	// 用授权码换取访问令牌
	tokenResp, err := app.feishuClient.ExchangeCodeForToken(code)
	if err != nil {
		return c.Redirect(http.StatusFound, "/?error=获取访问令牌失败: "+err.Error())
	}

	// 保存用户令牌
	now := time.Now().Unix()
	tokenExpiry := now + int64(tokenResp.Data.ExpiresIn)
	refreshExpiry := now + int64(tokenResp.Data.RefreshExpiresIn)

	err = app.config.UpdateUserTokens(
		tokenResp.Data.AccessToken,
		tokenResp.Data.RefreshToken,
		tokenExpiry,
		refreshExpiry,
	)
	if err != nil {
		return c.Redirect(http.StatusFound, "/?error=保存用户令牌失败: "+err.Error())
	}

	return c.Redirect(http.StatusFound, "/?success=授权成功")
}

// 退出登录处理器
func logoutHandler(c echo.Context) error {
	err := app.config.ClearUserTokens()
	if err != nil {
		return c.JSON(http.StatusInternalServerError, map[string]interface{}{
			"success": false,
			"error":   "退出登录失败: " + err.Error(),
		})
	}

	return c.JSON(http.StatusOK, map[string]interface{}{
		"success": true,
		"message": "已退出登录",
	})
}

func ListMeetingsHandler(w http.ResponseWriter, r *http.Request) {
	meetings, err := app.feishuClient.ListAllMeetings()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	type Meeting struct {
		ID        string `json:"id"`
		Topic     string `json:"topic,omitempty"`
		StartTime string `json:"start_time,omitempty"`
	}
	var result []Meeting
	for _, m := range meetings {
		result = append(result, Meeting{
			ID:        m.ID,
			Topic:     m.Topic,
			StartTime: m.MeetingNo, // 使用会议号作为StartTime字段
		})
	}
	json.NewEncoder(w).Encode(map[string]interface{}{
		"meetings": result,
	})
}

func DownloadAllMeetingsHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method Not Allowed", http.StatusMethodNotAllowed)
		return
	}
	downloadDir := "downloads"
	err := app.feishuClient.DownloadAllMeetingRecordings(downloadDir)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Write([]byte("全部会议录制下载完成"))
}

func DownloadSelectedMeetingsHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method Not Allowed", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		MeetingIDs []string `json:"meeting_ids"`
	}
	json.NewDecoder(r.Body).Decode(&req)
	downloadDir := "downloads"
	for _, id := range req.MeetingIDs {
		recording, err := app.feishuClient.GetMeetingRecording(id)
		if err != nil || recording == nil || recording.URL == "" {
			continue
		}
		minuteToken := feishu.ExtractMinuteToken(recording.URL)
		media, err := app.feishuClient.GetMinuteMedia(minuteToken)
		if err != nil || media == nil || media.URL == "" {
			continue
		}
		filePath := downloadDir + "/" + id + ".mp4"
		_ = feishu.DownloadFile(media.URL, filePath)
	}
	w.Write([]byte("选中会议录制下载完成"))
}

// 删除任务处理器
func deleteTaskHandler(c echo.Context) error {
	taskID := c.Param("id")
	if taskID == "" {
		return c.JSON(http.StatusBadRequest, map[string]string{"error": "任务ID不能为空"})
	}

	err := app.downloader.DeleteTask(taskID)
	if err != nil {
		return c.JSON(http.StatusNotFound, map[string]string{"error": err.Error()})
	}

	return c.JSON(http.StatusOK, map[string]string{"message": "任务删除成功"})
}

// 取消任务处理器
func cancelTaskHandler(c echo.Context) error {
	taskID := c.Param("id")
	if taskID == "" {
		return c.JSON(http.StatusBadRequest, map[string]string{"error": "任务ID不能为空"})
	}

	err := app.downloader.CancelTask(taskID)
	if err != nil {
		return c.JSON(http.StatusBadRequest, map[string]string{"error": err.Error()})
	}

	return c.JSON(http.StatusOK, map[string]string{"message": "任务取消成功"})
}

// 开始任务处理器
func startTaskHandler(c echo.Context) error {
	taskID := c.Param("id")
	if taskID == "" {
		return c.JSON(http.StatusBadRequest, map[string]string{"error": "任务ID不能为空"})
	}

	err := app.downloader.StartDownload(taskID)
	if err != nil {
		return c.JSON(http.StatusBadRequest, map[string]string{"error": err.Error()})
	}

	return c.JSON(http.StatusOK, map[string]string{"message": "任务启动成功"})
}

// startTokenKeepAlive 启动Token保活定时任务
func startTokenKeepAlive() {
	ticker := time.NewTicker(30 * time.Minute) // 每30分钟检查一次
	defer ticker.Stop()

	for {
		select {
		case <-ticker.C:
			if app.config.IsUserAuthorized() {
				feishuConfig := app.config.GetFeishuConfig()

				// 检查用户令牌是否即将过期（提前10分钟刷新）
				if feishuConfig.TokenExpiry > 0 {
					expiryTime := time.Unix(feishuConfig.TokenExpiry, 0)
					if time.Now().Add(10 * time.Minute).After(expiryTime) {
						fmt.Println("用户令牌即将过期，开始刷新...")

						tokenResp, err := app.feishuClient.RefreshUserToken()
						if err != nil {
							fmt.Printf("定时刷新用户令牌失败: %v\n", err)
						} else {
							err = app.config.UpdateUserTokens(
								tokenResp.Data.AccessToken,
								tokenResp.Data.RefreshToken,
								tokenResp.Data.ExpiresInDate,
								tokenResp.Data.RefreshExpiresInDate,
							)
							if err != nil {
								fmt.Printf("更新用户令牌配置失败: %v\n", err)
							} else {
								fmt.Println("用户令牌刷新成功")
							}
						}
					}
				}
			}
		}
	}
}

// startAutoDownload 启动自动下载定时任务
func startAutoDownload() {
	// 计算下次凌晨2点的时间
	now := time.Now()
	next2AM := time.Date(now.Year(), now.Month(), now.Day()+1, 2, 0, 0, 0, now.Location())

	// 如果现在已经过了今天的凌晨2点，则设置为明天凌晨2点
	if now.Hour() >= 2 {
		next2AM = next2AM.Add(24 * time.Hour)
	}

	// 等待到下次凌晨2点
	time.Sleep(time.Until(next2AM))

	// 每24小时执行一次
	ticker := time.NewTicker(24 * time.Hour)
	defer ticker.Stop()

	// 立即执行一次，然后按定时器执行
	executeAutoDownload()

	for {
		select {
		case <-ticker.C:
			executeAutoDownload()
		}
	}
}

// executeAutoDownload 执行自动下载
func executeAutoDownload() {
	downloadConfig := app.config.GetDownloadConfig()

	// 检查是否启用自动下载
	if !downloadConfig.AutoDownload {
		fmt.Println("自动下载未启用，跳过")
		return
	}

	// 检查配置和授权
	if !app.config.IsConfigured() || !app.config.IsUserAuthorized() {
		fmt.Println("应用未配置或用户未授权，跳过自动下载")
		return
	}

	fmt.Println("开始执行自动下载任务...")

	// 获取前一天的日期
	yesterday := time.Now().AddDate(0, 0, -1)

	// 获取日历ID
	feishuConfig := app.config.GetFeishuConfig()
	if feishuConfig.CalendarID == "" {
		fmt.Println("未配置日历ID，跳过自动下载")
		return
	}

	// 获取前一天的日历事件
	startTime := yesterday
	endTime := yesterday.Add(24 * time.Hour)

	fmt.Printf("获取日历事件，日期: %s\n", yesterday.Format("2006-01-02"))

	events, err := app.feishuClient.GetCalendarEvents(feishuConfig.CalendarID, startTime, endTime)
	if err != nil {
		fmt.Printf("获取日历事件失败: %v\n", err)
		return
	}

	fmt.Printf("找到 %d 个日历事件\n", len(events))

	// 获取会议详细信息并创建下载任务
	var downloadTasks []*feishu.DownloadTask

	for _, event := range events {
		meetingNo := event.GetMeetingNo()
		if meetingNo != "" {
			fmt.Printf("处理会议号: %s\n", meetingNo)

			// 使用较宽的时间范围来查找会议
			now := time.Now()
			queryStartTime := now.AddDate(0, 0, -30) // 30天前
			queryEndTime := now.AddDate(0, 0, 7)     // 7天后
			meetings, err := app.feishuClient.GetMeetingsByNo(meetingNo, queryStartTime, queryEndTime)
			if err != nil {
				fmt.Printf("获取会议详情失败 (会议号: %s): %v\n", meetingNo, err)
				continue
			}

			if len(meetings) == 0 {
				fmt.Printf("未找到会议 (会议号: %s)\n", meetingNo)
				continue
			}

			// 为每个会议创建下载任务
			for _, meeting := range meetings {
				task := app.downloader.CreateDownloadTask(meeting)
				downloadTasks = append(downloadTasks, task)
				fmt.Printf("创建下载任务: %s (会议: %s)\n", task.ID, meeting.Topic)
			}
		}
	}

	fmt.Printf("共创建 %d 个下载任务\n", len(downloadTasks))

	// 启动所有下载任务
	successCount := 0
	failCount := 0

	for _, task := range downloadTasks {
		err := app.downloader.StartDownload(task.ID)
		if err != nil {
			fmt.Printf("启动下载任务失败 (任务: %s): %v\n", task.ID, err)
			failCount++
		} else {
			fmt.Printf("启动下载任务成功: %s\n", task.ID)
			successCount++
		}

		// 避免同时启动太多任务，间隔1秒
		time.Sleep(1 * time.Second)
	}

	fmt.Printf("自动下载任务完成，成功: %d, 失败: %d\n", successCount, failCount)

	// TODO: 发送飞书机器人通知
}

// 获取会议下载状态
func getDownloadStatusHandler(c echo.Context) error {
	date := c.QueryParam("date")
	if date == "" {
		return c.JSON(http.StatusBadRequest, map[string]string{"error": "日期参数不能为空"})
	}

	// 解析日期
	targetDate, err := time.Parse("2006-01-02", date)
	if err != nil {
		return c.JSON(http.StatusBadRequest, map[string]string{"error": "日期格式错误"})
	}

	// 获取日历事件
	feishuConfig := app.config.GetFeishuConfig()
	if feishuConfig.CalendarID == "" {
		return c.JSON(http.StatusBadRequest, map[string]string{"error": "未配置日历ID"})
	}
	
	startTime := targetDate
	endTime := targetDate.Add(24 * time.Hour)
	events, err := app.feishuClient.GetCalendarEvents(feishuConfig.CalendarID, startTime, endTime)
	if err != nil {
		return c.JSON(http.StatusInternalServerError, map[string]string{"error": fmt.Sprintf("获取日历事件失败: %v", err)})
	}

	// 构建下载状态响应
	type DownloadStatus struct {
		MeetingNo    string                     `json:"meeting_no"`
		Topic        string                     `json:"topic"`
		IsDownloaded bool                       `json:"is_downloaded"`
		Files        []feishu.DownloadedFile    `json:"files,omitempty"`
		StartTime    time.Time                  `json:"start_time"`
	}

	var statusList []DownloadStatus

	for _, event := range events {
		if event.MeetingNo == "" {
			continue
		}

		// 转换FeishuTime为time.Time
		startTime, err := event.StartTime.ToTime()
		if err != nil {
			fmt.Printf("转换开始时间失败: %v\n", err)
			continue
		}
		
		// 检查是否已下载
		isDownloaded := app.downloader.IsDownloaded(event.GetMeetingNo(), startTime, event.GetTitle())
		var files []feishu.DownloadedFile
		if isDownloaded {
			files = app.downloader.GetDownloadedFiles(event.GetMeetingNo(), startTime, event.GetTitle())
		}

		statusList = append(statusList, DownloadStatus{
			MeetingNo:    event.GetMeetingNo(),
			Topic:        event.GetTitle(),
			IsDownloaded: isDownloaded,
			Files:        files,
			StartTime:    startTime,
		})
	}

	return c.JSON(http.StatusOK, map[string]interface{}{
		"date":   date,
		"status": statusList,
	})
}
