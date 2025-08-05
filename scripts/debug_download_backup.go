package main

import (
	"fmt"
	"log"
	"os"
	"time"

	"zima-echo-app/pkg/config"
	"zima-echo-app/pkg/download"
	"zima-echo-app/pkg/feishu"
	"zima-echo-app/pkg/notification"
)

func main() {
	if len(os.Args) < 2 {
		fmt.Println("使用方法: go run debug_download.go <会议号>")
		fmt.Println("例如: go run debug_download.go 838201192")
		os.Exit(1)
	}

	meetingNo := os.Args[1]
	fmt.Printf("开始调试会议下载，会议号: %s\n", meetingNo)

	// 初始化配置和客户端
	cfg := config.GetConfig()
	if !cfg.IsConfigured() {
		log.Fatal("请先配置飞书应用信息")
	}

	if !cfg.IsUserAuthorized() {
		log.Fatal("请先进行用户授权")
	}

	feishuClient := feishu.NewClient(cfg)
	notificationService := notification.NewNotificationService(cfg)
	downloader := download.NewDownloader(cfg, feishuClient, notificationService)

	// 步骤1: 获取会议信息
	fmt.Printf("\n=== 步骤1: 获取会议信息 ===\n")
	// 使用较宽的时间范围来查找会议
	now := time.Now()
	startTime := now.AddDate(0, 0, -30) // 30天前
	endTime := now.AddDate(0, 0, 7)     // 7天后
	meetings, err := feishuClient.GetMeetingsByNo(meetingNo, startTime, endTime)
	if err != nil {
		log.Fatalf("获取会议信息失败: %v", err)
	}

	if len(meetings) == 0 {
		log.Fatal("未找到对应的会议")
	}

	meeting := meetings[0]
	fmt.Printf("找到会议: %s (ID: %s)\n", meeting.Topic, meeting.ID)

	// 步骤2: 获取录制文件
	fmt.Printf("\n=== 步骤2: 获取录制文件 ===\n")
	recording, err := feishuClient.GetMeetingRecording(meeting.ID)
	if err != nil {
		log.Fatalf("获取录制文件失败: %v", err)
	}

	if recording == nil || recording.URL == "" {
		log.Fatal("录制文件不存在或URL为空")
	}

	fmt.Printf("录制文件URL: %s\n", recording.URL)

	// 步骤3: 提取妙记令牌
	fmt.Printf("\n=== 步骤3: 提取妙记令牌 ===\n")
	minuteToken := feishu.ExtractMinuteToken(recording.URL)
	if minuteToken == "" {
		log.Fatal("无法从录制URL中提取妙记令牌")
	}

	fmt.Printf("妙记令牌: %s\n", minuteToken)

	// 步骤4: 获取妙记媒体文件
	fmt.Printf("\n=== 步骤4: 获取妙记媒体文件 ===\n")
	media, err := feishuClient.GetMinuteMedia(minuteToken)
	if err != nil {
		log.Fatalf("获取妙记媒体失败: %v", err)
	}

	if media == nil {
		log.Fatal("妙记媒体对象为空")
	}

	if media.URL == "" {
		log.Fatal("媒体文件URL为空")
	}

	fmt.Printf("媒体文件URL: %s\n", media.URL)
	fmt.Printf("媒体类型: %s\n", media.MediaType)
	fmt.Printf("文件大小: %d bytes\n", media.FileSize)

	// 步骤5: 创建并执行下载任务
	fmt.Printf("\n=== 步骤5: 创建并执行下载任务 ===\n")
	task := downloader.CreateDownloadTask(meeting)
	fmt.Printf("创建下载任务: %s\n", task.ID)

	// 开始下载
	if err := downloader.StartDownload(task.ID); err != nil {
		log.Fatalf("启动下载任务失败: %v", err)
	}

	fmt.Printf("下载任务已启动，请查看任务状态\n")

	// 等待一段时间后检查任务状态
	fmt.Printf("\n=== 任务状态监控 ===\n")
	for i := 0; i < 60; i++ { // 最多等待60秒
		task, exists := downloader.GetTask(task.ID)
		if !exists {
			fmt.Printf("任务不存在\n")
			break
		}

		fmt.Printf("任务状态: %s, 进度: %d%%, 错误: %s\n", 
			task.Status, task.Progress, task.Error)

		if task.Status == "completed" {
			fmt.Printf("下载完成！\n")
			fmt.Printf("下载的文件:\n")
			for _, file := range task.Files {
				fmt.Printf("  - %s (%s, %d bytes)\n", file.FileName, file.Type, file.FileSize)
			}
			break
		}

		if task.Status == "failed" {
			fmt.Printf("下载失败: %s\n", task.Error)
			break
		}

		// 等待1秒
		time.Sleep(1 * time.Second)
	}
}