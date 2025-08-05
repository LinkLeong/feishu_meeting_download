package download

import (
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"zima-echo-app/pkg/config"
	"zima-echo-app/pkg/feishu"
	"zima-echo-app/pkg/notification"
)

// Downloader 下载器
type Downloader struct {
	config       *config.AppConfig
	feishuClient *feishu.Client
	notificationService *notification.NotificationService
	tasks        map[string]*feishu.DownloadTask
	mu           sync.RWMutex
	httpClient   *http.Client
}

// NewDownloader 创建新的下载器
func NewDownloader(cfg *config.AppConfig, client *feishu.Client, notificationService *notification.NotificationService) *Downloader {
	return &Downloader{
		config:       cfg,
		feishuClient: client,
		notificationService: notificationService,
		tasks:        make(map[string]*feishu.DownloadTask),
		httpClient: &http.Client{
			Timeout: 30 * time.Minute, // 下载超时时间
		},
	}
}

// CreateDownloadTask 创建下载任务
func (d *Downloader) CreateDownloadTask(meeting feishu.Meeting) *feishu.DownloadTask {
	d.mu.Lock()
	defer d.mu.Unlock()

	taskID := fmt.Sprintf("task_%s_%d", meeting.MeetingNo, time.Now().Unix())
	task := &feishu.DownloadTask{
		ID:        taskID,
		MeetingID: meeting.ID,
		MeetingNo: meeting.MeetingNo,
		Topic:     meeting.Topic,
		StartTime: meeting.StartTime,
		Status:    "pending",
		Progress:  0,
		CreatedAt: time.Now(),
		Files:     []feishu.DownloadedFile{},
	}

	d.tasks[taskID] = task
	fmt.Printf("任务已创建并存储: %s, 当前任务总数: %d\n", taskID, len(d.tasks))
	return task
}

// GetTask 获取下载任务
func (d *Downloader) GetTask(taskID string) (*feishu.DownloadTask, bool) {
	d.mu.RLock()
	defer d.mu.RUnlock()
	task, exists := d.tasks[taskID]
	return task, exists
}

// GetAllTasks 获取所有下载任务
func (d *Downloader) GetAllTasks() []*feishu.DownloadTask {
	d.mu.RLock()
	defer d.mu.RUnlock()

	fmt.Printf("GetAllTasks: 当前存储的任务数量: %d\n", len(d.tasks))
	for taskID, task := range d.tasks {
		fmt.Printf("  任务: %s, 状态: %s, 主题: %s\n", taskID, task.Status, task.Topic)
	}

	tasks := make([]*feishu.DownloadTask, 0, len(d.tasks))
	for _, task := range d.tasks {
		tasks = append(tasks, task)
	}
	return tasks
}

// DeleteTask 删除下载任务
func (d *Downloader) DeleteTask(taskID string) error {
	d.mu.Lock()
	defer d.mu.Unlock()

	task, exists := d.tasks[taskID]
	if !exists {
		return fmt.Errorf("任务不存在: %s", taskID)
	}

	// 如果任务正在运行，先停止它
	if task.Status == "running" {
		// 这里可以添加停止下载的逻辑
		task.Status = "cancelled"
	}

	// 从任务列表中删除
	delete(d.tasks, taskID)
	fmt.Printf("任务已删除: %s, 剩余任务数量: %d\n", taskID, len(d.tasks))

	return nil
}

// CancelTask 取消下载任务
func (d *Downloader) CancelTask(taskID string) error {
	d.mu.Lock()
	defer d.mu.Unlock()

	task, exists := d.tasks[taskID]
	if !exists {
		return fmt.Errorf("任务不存在: %s", taskID)
	}

	if task.Status != "running" {
		return fmt.Errorf("任务未在运行中: %s", taskID)
	}

	// 设置任务状态为已取消
	task.Status = "cancelled"
	fmt.Printf("任务已取消: %s\n", taskID)

	return nil
}

// StartDownload 开始下载任务
func (d *Downloader) StartDownload(taskID string) error {
	task, exists := d.GetTask(taskID)
	if !exists {
		return fmt.Errorf("任务不存在: %s", taskID)
	}

	if task.Status == "downloading" {
		return fmt.Errorf("任务正在下载中")
	}

	// 异步执行下载
	go d.executeDownload(task)
	return nil
}

// executeDownload 执行下载
func (d *Downloader) executeDownload(task *feishu.DownloadTask) {
	fmt.Printf("开始执行下载任务: %s (会议: %s)\n", task.ID, task.Topic)
	d.updateTaskStatus(task.ID, "downloading", 0, "正在准备下载...")

	// 创建会议文件夹
	downloadConfig := d.config.GetDownloadConfig()
	meetingDir := d.createMeetingDirectory(downloadConfig.DownloadPath, task)
	fmt.Printf("创建会议目录: %s\n", meetingDir)

	// 获取录制文件
	fmt.Printf("获取会议录制文件，会议ID: %s\n", task.MeetingID)
	recording, err := d.feishuClient.GetMeetingRecording(task.MeetingID)
	if err != nil {
		errorMsg := fmt.Sprintf("获取录制文件失败: %v", err)
		fmt.Printf("错误: %s\n", errorMsg)
		d.updateTaskStatus(task.ID, "failed", 0, errorMsg)
		// 发送失败通知
		if d.notificationService != nil {
			if notifyErr := d.notificationService.SendDownloadFailedNotification(task); notifyErr != nil {
				fmt.Printf("发送失败通知失败: %v\n", notifyErr)
			}
		}
		return
	}

	if recording == nil {
		errorMsg := "录制文件为空"
		fmt.Printf("错误: %s\n", errorMsg)
		d.updateTaskStatus(task.ID, "failed", 0, errorMsg)
		// 发送失败通知
		if d.notificationService != nil {
			if notifyErr := d.notificationService.SendDownloadFailedNotification(task); notifyErr != nil {
				fmt.Printf("发送失败通知失败: %v\n", notifyErr)
			}
		}
		return
	}

	fmt.Printf("录制文件URL: %s\n", recording.URL)

	// 下载录制文件
	if recording.URL != "" {
		minuteToken := feishu.ExtractMinuteToken(recording.URL)
		fmt.Printf("提取的妙记令牌: %s\n", minuteToken)
		
		if minuteToken != "" {
			d.updateTaskStatus(task.ID, "downloading", 10, "开始下载媒体文件...")
			err := d.downloadMinuteMedia(task, meetingDir, minuteToken)
			if err != nil {
				errorMsg := fmt.Sprintf("下载媒体文件失败: %v", err)
				fmt.Printf("错误: %s\n", errorMsg)
				d.updateTaskStatus(task.ID, "failed", 50, errorMsg)
				// 发送失败通知
				if d.notificationService != nil {
					if notifyErr := d.notificationService.SendDownloadFailedNotification(task); notifyErr != nil {
						fmt.Printf("发送失败通知失败: %v\n", notifyErr)
					}
				}
				return
			}
		} else {
			errorMsg := "无法从录制URL中提取妙记令牌"
			fmt.Printf("错误: %s\n", errorMsg)
			d.updateTaskStatus(task.ID, "failed", 10, errorMsg)
			// 发送失败通知
			if d.notificationService != nil {
				if notifyErr := d.notificationService.SendDownloadFailedNotification(task); notifyErr != nil {
					fmt.Printf("发送失败通知失败: %v\n", notifyErr)
				}
			}
			return
		}
	} else {
		errorMsg := "录制文件URL为空"
		fmt.Printf("错误: %s\n", errorMsg)
		d.updateTaskStatus(task.ID, "failed", 5, errorMsg)
		// 发送失败通知
		if d.notificationService != nil {
			if notifyErr := d.notificationService.SendDownloadFailedNotification(task); notifyErr != nil {
				fmt.Printf("发送失败通知失败: %v\n", notifyErr)
			}
		}
		return
	}

	fmt.Printf("下载任务完成: %s\n", task.ID)
	d.updateTaskStatus(task.ID, "completed", 100, "")
	d.updateTaskCompletedTime(task.ID)
	
	// 发送成功通知
	if d.notificationService != nil {
		if notifyErr := d.notificationService.SendDownloadCompleteNotification(task); notifyErr != nil {
			fmt.Printf("发送成功通知失败: %v\n", notifyErr)
		}
	}
}

// downloadMinuteMedia 下载妙记媒体文件和转录
func (d *Downloader) downloadMinuteMedia(task *feishu.DownloadTask, meetingDir, minuteToken string) error {
	// 下载媒体文件
	media, err := d.feishuClient.GetMinuteMedia(minuteToken)
	if err != nil {
		return fmt.Errorf("获取妙记媒体失败: %v", err)
	}

	if media == nil {
		return fmt.Errorf("妙记媒体对象为空")
	}

	if media.URL == "" {
		return fmt.Errorf("媒体文件URL为空")
	}

	// 确定文件扩展名
	var ext string
	switch media.MediaType {
	case "video":
		ext = ".mp4"
	case "audio":
		ext = ".mp3"
	default:
		// 飞书会议录制通常是视频文件，默认使用.mp4扩展名
		ext = ".mp4"
	}

	fileName := fmt.Sprintf("%s_%s%s", task.Topic, media.MediaType, ext)
	fileName = d.sanitizeFileName(fileName)
	filePath := filepath.Join(meetingDir, fileName)

	// 检查文件是否已存在（防重复下载）
	if _, err := os.Stat(filePath); err == nil {
		fmt.Printf("媒体文件已存在，跳过下载: %s\n", filePath)
		d.updateTaskStatus(task.ID, "downloading", 50, "媒体文件已存在，跳过下载")

		// 添加到已下载文件列表
		fileInfo, _ := os.Stat(filePath)
		d.addDownloadedFile(task.ID, feishu.DownloadedFile{
			Type:     media.MediaType,
			FileName: fileName,
			FilePath: filePath,
			FileSize: fileInfo.Size(),
		})
	} else {
		// 下载媒体文件，支持重试
		maxRetries := 3
		var downloadErr error
		
		for attempt := 1; attempt <= maxRetries; attempt++ {
			fmt.Printf("开始下载媒体文件 (尝试 %d/%d): %s\n", attempt, maxRetries, media.URL)
			
			downloadErr = d.downloadFile(media.URL, filePath, func(progress int) {
				d.updateTaskStatus(task.ID, "downloading", progress/2, "") // 媒体文件占50%进度
			})

			if downloadErr == nil {
				break // 下载成功，跳出重试循环
			}

			fmt.Printf("下载失败 (尝试 %d/%d): %v\n", attempt, maxRetries, downloadErr)
			
			if attempt < maxRetries {
				fmt.Printf("等待5秒后重试...\n")
				time.Sleep(5 * time.Second)
			}
		}

		if downloadErr != nil {
			return fmt.Errorf("下载媒体文件失败，已重试%d次: %v", maxRetries, downloadErr)
		}

		// 获取文件大小
		fileInfo, err := os.Stat(filePath)
		if err != nil {
			return fmt.Errorf("获取文件信息失败: %v", err)
		}

		fmt.Printf("媒体文件下载成功: %s, 大小: %d bytes\n", filePath, fileInfo.Size())

		// 添加到已下载文件列表
		d.addDownloadedFile(task.ID, feishu.DownloadedFile{
			Type:     media.MediaType,
			FileName: fileName,
			FilePath: filePath,
			FileSize: fileInfo.Size(),
		})
	}

	// 下载转录文件
	err = d.downloadTranscript(task, meetingDir, minuteToken)
	if err != nil {
		fmt.Printf("下载转录文件失败: %v\n", err)
		// 转录下载失败不影响整体任务
	}

	return nil
}

// downloadTranscript 下载转录文件
func (d *Downloader) downloadTranscript(task *feishu.DownloadTask, meetingDir, minuteToken string) error {
	transcript, err := d.feishuClient.GetMinuteTranscript(minuteToken)
	if err != nil {
		return fmt.Errorf("获取妙记转录失败: %v", err)
	}

	if len(transcript.Segments) == 0 {
		return fmt.Errorf("转录内容为空")
	}

	// 生成转录文件内容
	transcriptContent := d.formatTranscript(transcript)

	fileName := fmt.Sprintf("%s_transcript.txt", task.Topic)
	fileName = d.sanitizeFileName(fileName)
	filePath := filepath.Join(meetingDir, fileName)

	// 检查文件是否已存在（防重复下载）
	if _, err := os.Stat(filePath); err == nil {
		fmt.Printf("转录文件已存在，跳过下载: %s\n", filePath)
		d.updateTaskStatus(task.ID, "downloading", 100, "转录文件已存在，跳过下载")

		fileInfo, _ := os.Stat(filePath)
		d.addDownloadedFile(task.ID, feishu.DownloadedFile{
			Type:     "transcript",
			FileName: fileName,
			FilePath: filePath,
			FileSize: fileInfo.Size(),
		})
		return nil
	}

	// 写入转录文件
	err = os.WriteFile(filePath, []byte(transcriptContent), 0644)
	if err != nil {
		return fmt.Errorf("写入转录文件失败: %v", err)
	}

	// 获取文件大小
	fileInfo, err := os.Stat(filePath)
	if err != nil {
		return fmt.Errorf("获取转录文件信息失败: %v", err)
	}

	// 添加到已下载文件列表
	d.addDownloadedFile(task.ID, feishu.DownloadedFile{
		Type:     "transcript",
		FileName: fileName,
		FilePath: filePath,
		FileSize: fileInfo.Size(),
	})

	d.updateTaskStatus(task.ID, "downloading", 100, "") // 转录完成，进度100%

	return nil
}

// formatTranscript 格式化转录内容
func (d *Downloader) formatTranscript(transcript *feishu.MinuteTranscript) string {
	var content strings.Builder

	content.WriteString(fmt.Sprintf("会议转录\n"))
	content.WriteString(fmt.Sprintf("语言: %s\n", transcript.Language))
	content.WriteString(fmt.Sprintf("时长: %s毫秒\n", transcript.Duration))
	content.WriteString(fmt.Sprintf("生成时间: %s\n\n", time.Now().Format("2006-01-02 15:04:05")))

	for i, segment := range transcript.Segments {
		startTime := d.formatTime(segment.StartTime)
		endTime := d.formatTime(segment.EndTime)
		speaker := segment.Speaker
		if speaker == "" {
			speaker = "未知"
		}

		content.WriteString(fmt.Sprintf("[%d] %s - %s | %s\n", i+1, startTime, endTime, speaker))
		content.WriteString(fmt.Sprintf("%s\n\n", segment.Text))
	}

	return content.String()
}

// formatTime 格式化时间（毫秒转为时:分:秒格式）
func (d *Downloader) formatTime(millisStr string) string {
	millis, err := strconv.ParseInt(millisStr, 10, 64)
	if err != nil {
		return millisStr
	}

	seconds := millis / 1000
	minutes := seconds / 60
	hours := minutes / 60

	return fmt.Sprintf("%02d:%02d:%02d", hours, minutes%60, seconds%60)
}

// downloadFile 下载文件（高性能优化版本）
func (d *Downloader) downloadFile(url, filePath string, progressCallback func(int)) error {
	fmt.Printf("开始下载文件: %s -> %s\n", url, filePath)
	
	// 检查是否支持断点续传
	existingSize := int64(0)
	if info, err := os.Stat(filePath); err == nil {
		existingSize = info.Size()
		fmt.Printf("检测到已存在文件，大小: %d bytes，尝试断点续传\n", existingSize)
	}
	
	// 创建HTTP请求
	req, err := http.NewRequest("GET", url, nil)
	if err != nil {
		return fmt.Errorf("创建下载请求失败: %v", err)
	}
	
	// 添加必要的请求头
	req.Header.Set("User-Agent", "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36")
	req.Header.Set("Accept", "*/*")
	req.Header.Set("Accept-Encoding", "identity") // 避免压缩，便于计算进度
	req.Header.Set("Connection", "keep-alive") // 保持连接
	
	// 如果文件已存在且大小大于0，尝试断点续传
	if existingSize > 0 {
		req.Header.Set("Range", fmt.Sprintf("bytes=%d-", existingSize))
	}
	
	// 创建高性能HTTP客户端
	client := &http.Client{
		Timeout: 60 * time.Minute, // 增加超时时间到60分钟
		Transport: &http.Transport{
			MaxIdleConns:          200,  // 增加最大空闲连接数
			MaxIdleConnsPerHost:   50,   // 增加每个主机的最大空闲连接数
			MaxConnsPerHost:       100,  // 增加每个主机的最大连接数
			IdleConnTimeout:       120 * time.Second, // 增加空闲连接超时
			TLSHandshakeTimeout:   30 * time.Second,  // TLS握手超时
			ResponseHeaderTimeout: 60 * time.Second,  // 响应头超时
			ExpectContinueTimeout: 10 * time.Second,  // Expect Continue超时
			DisableCompression:    true,              // 禁用压缩以提高速度
			WriteBufferSize:       64 * 1024,         // 64KB写缓冲
			ReadBufferSize:        64 * 1024,         // 64KB读缓冲
		},
	}
	
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("请求文件失败: %v", err)
	}
	defer resp.Body.Close()

	fmt.Printf("下载响应状态码: %d, Content-Length: %d\n", resp.StatusCode, resp.ContentLength)

	// 检查响应状态码（支持断点续传的206状态码）
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusPartialContent {
		// 如果是416错误（Range Not Satisfiable），说明文件已完整下载
		if resp.StatusCode == http.StatusRequestedRangeNotSatisfiable {
			fmt.Printf("文件已完整下载，跳过\n")
			if progressCallback != nil {
				progressCallback(100)
			}
			return nil
		}
		// 读取错误响应体
		body, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("下载失败，状态码: %d, 响应: %s", resp.StatusCode, string(body))
	}

	// 确保目录存在
	dir := filepath.Dir(filePath)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return fmt.Errorf("创建目录失败: %v", err)
	}

	// 创建或打开文件（支持断点续传）
	var file *os.File
	if existingSize > 0 && resp.StatusCode == http.StatusPartialContent {
		// 断点续传模式：以追加方式打开文件
		file, err = os.OpenFile(filePath, os.O_WRONLY|os.O_APPEND, 0644)
		if err != nil {
			return fmt.Errorf("打开文件失败: %v", err)
		}
		fmt.Printf("断点续传模式：从 %d bytes 开始下载\n", existingSize)
	} else {
		// 普通模式：创建新文件
		file, err = os.Create(filePath)
		if err != nil {
			return fmt.Errorf("创建文件失败: %v", err)
		}
		existingSize = 0 // 重置已下载大小
	}
	defer file.Close()

	// 获取文件大小（包含断点续传的情况）
	contentLength := resp.ContentLength
	totalSize := contentLength + existingSize // 文件总大小
	var downloaded int64 = existingSize       // 已下载大小（包含之前下载的部分）

	// 使用超大缓冲区提高下载速度（8MB缓冲区）
	buffer := make([]byte, 8*1024*1024) // 8MB buffer，极大提高下载效率
	lastProgress := -1
	lastUpdateTime := time.Now()
	updateInterval := 500 * time.Millisecond // 每500ms最多更新一次进度
	
	fmt.Printf("开始下载，缓冲区大小: %d MB，总文件大小: %d bytes\n", len(buffer)/(1024*1024), totalSize)
	
	// 使用高性能的分块下载
	for {
		n, err := resp.Body.Read(buffer)
		if n > 0 {
			// 批量写入，减少系统调用
			_, writeErr := file.Write(buffer[:n])
			if writeErr != nil {
				return fmt.Errorf("写入文件失败: %v", writeErr)
			}
			downloaded += int64(n)

			// 优化进度更新：限制更新频率，减少CPU占用
			if totalSize > 0 && progressCallback != nil {
				now := time.Now()
				progress := int((downloaded * 100) / totalSize)
				
				// 只在进度变化且距离上次更新超过间隔时才更新
				if progress != lastProgress && now.Sub(lastUpdateTime) >= updateInterval {
					progressCallback(progress)
					lastProgress = progress
					lastUpdateTime = now
					
					// 计算下载速度
					speed := float64(downloaded-existingSize) / time.Since(lastUpdateTime.Add(-updateInterval)).Seconds()
					fmt.Printf("下载进度: %d%% (%d/%d bytes) 速度: %.2f MB/s\n", 
						progress, downloaded, totalSize, speed/(1024*1024))
				}
			}
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			return fmt.Errorf("读取响应失败: %v", err)
		}
	}

	// 确保最终进度为100%
	if progressCallback != nil {
		progressCallback(100)
	}

	// 计算总下载时间和平均速度
	totalTime := time.Since(lastUpdateTime.Add(-updateInterval))
	avgSpeed := float64(downloaded-existingSize) / totalTime.Seconds()
	fmt.Printf("文件下载完成: %s\n", filePath)
	fmt.Printf("总大小: %d bytes, 本次下载: %d bytes\n", downloaded, downloaded-existingSize)
	fmt.Printf("下载时间: %.2f秒, 平均速度: %.2f MB/s\n", totalTime.Seconds(), avgSpeed/(1024*1024))
	return nil
}

// createMeetingDirectory 创建会议目录
func (d *Downloader) createMeetingDirectory(basePath string, task *feishu.DownloadTask) string {
	// 格式: YYYY-MM-DD_会议主题_会议号
	dirName := fmt.Sprintf("%s_%s_%s",
		task.StartTime.Format("2006-01-02"),
		d.sanitizeFileName(task.Topic),
		task.MeetingNo,
	)

	meetingDir := filepath.Join(basePath, dirName)
	os.MkdirAll(meetingDir, 0755)
	return meetingDir
}

// sanitizeFileName 清理文件名
func (d *Downloader) sanitizeFileName(fileName string) string {
	// 替换不安全的字符
	replacer := strings.NewReplacer(
		"/", "_",
		"\\", "_",
		":", "_",
		"*", "_",
		"?", "_",
		"\"", "_",
		"<", "_",
		">", "_",
		"|", "_",
	)
	return replacer.Replace(fileName)
}

// updateTaskStatus 更新任务状态
func (d *Downloader) updateTaskStatus(taskID, status string, progress int, errorMsg string) {
	d.mu.Lock()
	defer d.mu.Unlock()

	if task, exists := d.tasks[taskID]; exists {
		task.Status = status
		task.Progress = progress
		task.Error = errorMsg
	}
}

// updateTaskCompletedTime 更新任务完成时间
func (d *Downloader) updateTaskCompletedTime(taskID string) {
	d.mu.Lock()
	defer d.mu.Unlock()

	if task, exists := d.tasks[taskID]; exists {
		task.CompletedAt = time.Now()
	}
}

// addDownloadedFile 添加已下载文件
func (d *Downloader) addDownloadedFile(taskID string, file feishu.DownloadedFile) {
	d.mu.Lock()
	defer d.mu.Unlock()

	if task, exists := d.tasks[taskID]; exists {
		task.Files = append(task.Files, file)
	}
}

// IsDownloaded 检查会议是否已下载
func (d *Downloader) IsDownloaded(meetingNo string, startTime time.Time, topic string) bool {
	downloadConfig := d.config.GetDownloadConfig()
	
	// 构建会议目录名称
	dirName := fmt.Sprintf("%s_%s_%s",
		startTime.Format("2006-01-02"),
		d.sanitizeFileName(topic),
		meetingNo,
	)
	
	meetingDir := filepath.Join(downloadConfig.DownloadPath, dirName)
	
	// 检查目录是否存在
	if _, err := os.Stat(meetingDir); os.IsNotExist(err) {
		return false
	}
	
	// 检查目录中是否有文件
	files, err := os.ReadDir(meetingDir)
	if err != nil {
		return false
	}
	
	// 如果目录中有文件，认为已下载
	for _, file := range files {
		if !file.IsDir() && file.Name() != ".DS_Store" {
			return true
		}
	}
	
	return false
}

// GetDownloadedFiles 获取已下载的文件信息
func (d *Downloader) GetDownloadedFiles(meetingNo string, startTime time.Time, topic string) []feishu.DownloadedFile {
	downloadConfig := d.config.GetDownloadConfig()
	
	// 构建会议目录名称
	dirName := fmt.Sprintf("%s_%s_%s",
		startTime.Format("2006-01-02"),
		d.sanitizeFileName(topic),
		meetingNo,
	)
	
	meetingDir := filepath.Join(downloadConfig.DownloadPath, dirName)
	var downloadedFiles []feishu.DownloadedFile
	
	// 检查目录是否存在
	if _, err := os.Stat(meetingDir); os.IsNotExist(err) {
		return downloadedFiles
	}
	
	// 读取目录中的文件
	files, err := os.ReadDir(meetingDir)
	if err != nil {
		return downloadedFiles
	}
	
	for _, file := range files {
		if !file.IsDir() && file.Name() != ".DS_Store" {
			filePath := filepath.Join(meetingDir, file.Name())
			fileInfo, err := file.Info()
			if err != nil {
				continue
			}
			
			// 根据文件扩展名判断类型
			var fileType string
			ext := strings.ToLower(filepath.Ext(file.Name()))
			switch ext {
			case ".mp4", ".avi", ".mov":
				fileType = "video"
			case ".mp3", ".wav", ".m4a":
				fileType = "audio"
			case ".txt":
				fileType = "transcript"
			default:
				fileType = "unknown"
			}
			
			downloadedFiles = append(downloadedFiles, feishu.DownloadedFile{
				Type:     fileType,
				FileName: file.Name(),
				FilePath: filePath,
				FileSize: fileInfo.Size(),
			})
		}
	}
	
	return downloadedFiles
}
