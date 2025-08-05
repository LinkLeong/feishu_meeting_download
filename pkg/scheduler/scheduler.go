package scheduler

import (
	"log"
	"time"

	"github.com/robfig/cron/v3"

	"zima-echo-app/pkg/config"
	"zima-echo-app/pkg/download"
	"zima-echo-app/pkg/feishu"
)

// Scheduler 定时任务调度器
type Scheduler struct {
	cron         *cron.Cron
	config       *config.AppConfig
	feishuClient *feishu.Client
	downloader   *download.Downloader
}

// NewScheduler 创建新的调度器
func NewScheduler(cfg *config.AppConfig, client *feishu.Client, downloader *download.Downloader) *Scheduler {
	return &Scheduler{
		cron:         cron.New(),
		config:       cfg,
		feishuClient: client,
		downloader:   downloader,
	}
}

// Start 启动调度器
func (s *Scheduler) Start() error {
	downloadConfig := s.config.GetDownloadConfig()

	if !downloadConfig.AutoDownload {
		log.Println("自动下载已禁用")
		return nil
	}

	// 根据配置设置定时任务
	var cronSpec string
	switch downloadConfig.DownloadInterval {
	case "daily":
		// 每天凌晨2点执行
		cronSpec = "0 2 * * *"
	case "weekly":
		// 每周一凌晨2点执行
		cronSpec = "0 2 * * 1"
	default:
		cronSpec = "0 2 * * *" // 默认每天
	}

	// 添加定时任务
	_, err := s.cron.AddFunc(cronSpec, s.autoDownloadTask)
	if err != nil {
		return err
	}

	s.cron.Start()
	log.Printf("定时下载任务已启动，执行计划: %s", cronSpec)
	return nil
}

// Stop 停止调度器
func (s *Scheduler) Stop() {
	s.cron.Stop()
	log.Println("定时下载任务已停止")
}

// autoDownloadTask 自动下载任务
func (s *Scheduler) autoDownloadTask() {
	log.Println("开始执行自动下载任务...")

	if !s.config.IsConfigured() {
		log.Println("飞书配置未设置，跳过自动下载")
		return
	}

	downloadConfig := s.config.GetDownloadConfig()

	// 计算时间范围
	var startTime, endTime time.Time
	now := time.Now()

	switch downloadConfig.DownloadInterval {
	case "daily":
		// 下载前一天的会议
		yesterday := now.AddDate(0, 0, -1)
		startTime = time.Date(yesterday.Year(), yesterday.Month(), yesterday.Day(), 0, 0, 0, 0, yesterday.Location())
		endTime = startTime.Add(24 * time.Hour)
	case "weekly":
		// 下载前一周的会议
		weekAgo := now.AddDate(0, 0, -7)
		startTime = time.Date(weekAgo.Year(), weekAgo.Month(), weekAgo.Day(), 0, 0, 0, 0, weekAgo.Location())
		endTime = now
	default:
		// 默认下载前一天
		yesterday := now.AddDate(0, 0, -1)
		startTime = time.Date(yesterday.Year(), yesterday.Month(), yesterday.Day(), 0, 0, 0, 0, yesterday.Location())
		endTime = startTime.Add(24 * time.Hour)
	}

	log.Printf("下载时间范围: %s 到 %s", startTime.Format("2006-01-02 15:04"), endTime.Format("2006-01-02 15:04"))

	// 获取日历事件
	feishuConfig := s.config.GetFeishuConfig()
	if feishuConfig.CalendarID == "" {
		log.Printf("日历ID未配置，跳过自动下载")
		return
	}

	events, err := s.feishuClient.GetCalendarEvents(feishuConfig.CalendarID, startTime, endTime)
	if err != nil {
		log.Printf("获取日历事件失败: %v", err)
		return
	}

	log.Printf("找到 %d 个日历事件", len(events))

	// 处理每个事件
	downloadCount := 0
	for _, event := range events {
		if event.MeetingNo == "" {
			continue
		}

		// 获取会议信息
		meetings, err := s.feishuClient.GetMeetingsByNo(event.MeetingNo, startTime, endTime)
		if err != nil {
			log.Printf("获取会议信息失败 (会议号: %s): %v", event.MeetingNo, err)
			continue
		}

		// 为每个会议创建下载任务
		for _, meeting := range meetings {
			task := s.downloader.CreateDownloadTask(meeting)
			err := s.downloader.StartDownload(task.ID)
			if err != nil {
				log.Printf("启动下载任务失败 (会议: %s): %v", meeting.Topic, err)
			} else {
				log.Printf("已创建下载任务: %s (会议: %s)", task.ID, meeting.Topic)
				downloadCount++
			}
		}
	}

	log.Printf("自动下载任务完成，共创建 %d 个下载任务", downloadCount)
}

// UpdateSchedule 更新调度计划
func (s *Scheduler) UpdateSchedule() error {
	// 停止当前调度
	s.Stop()

	// 重新启动
	return s.Start()
}
