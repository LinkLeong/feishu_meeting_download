package main

import (
	"fmt"
	"log"
	"os"
	"time"

	"zima-echo-app/pkg/config"
	"zima-echo-app/pkg/feishu"
)

func main() {
	if len(os.Args) < 2 {
		fmt.Println("使用方法: go run test_api.go <会议号>")
		fmt.Println("例如: go run test_api.go 838201192")
		os.Exit(1)
	}

	meetingNo := os.Args[1]
	fmt.Printf("测试API调用，会议号: %s\n", meetingNo)

	// 初始化配置和客户端
	cfg := config.GetConfig()
	if !cfg.IsConfigured() {
		log.Fatal("请先配置飞书应用信息")
	}

	if !cfg.IsUserAuthorized() {
		log.Fatal("请先进行用户授权")
	}

	feishuClient := feishu.NewClient(cfg)

	// 测试1: 获取会议信息
	fmt.Printf("\n=== 测试1: 获取会议信息 ===\n")
	// 使用较宽的时间范围来查找会议
	now := time.Now()
	startTime := now.AddDate(0, 0, -30) // 30天前
	endTime := now.AddDate(0, 0, 7)     // 7天后
	meetings, err := feishuClient.GetMeetingsByNo(meetingNo, startTime, endTime)
	if err != nil {
		fmt.Printf("❌ 获取会议信息失败: %v\n", err)
		return
	}

	if len(meetings) == 0 {
		fmt.Printf("❌ 未找到对应的会议\n")
		return
	}

	meeting := meetings[0]
	fmt.Printf("✅ 找到会议: %s (ID: %s)\n", meeting.Topic, meeting.ID)

	// 测试2: 获取录制文件
	fmt.Printf("\n=== 测试2: 获取录制文件 ===\n")
	recording, err := feishuClient.GetMeetingRecording(meeting.ID)
	if err != nil {
		fmt.Printf("❌ 获取录制文件失败: %v\n", err)
		return
	}

	if recording == nil {
		fmt.Printf("❌ 录制文件对象为空\n")
		return
	}

	if recording.URL == "" {
		fmt.Printf("❌ 录制文件URL为空\n")
		return
	}

	fmt.Printf("✅ 录制文件URL: %s\n", recording.URL)

	// 测试3: 提取妙记令牌
	fmt.Printf("\n=== 测试3: 提取妙记令牌 ===\n")
	minuteToken := feishu.ExtractMinuteToken(recording.URL)
	if minuteToken == "" {
		fmt.Printf("❌ 无法从录制URL中提取妙记令牌\n")
		return
	}

	fmt.Printf("✅ 妙记令牌: %s\n", minuteToken)

	// 测试4: 获取妙记媒体文件
	fmt.Printf("\n=== 测试4: 获取妙记媒体文件 ===\n")
	media, err := feishuClient.GetMinuteMedia(minuteToken)
	if err != nil {
		fmt.Printf("❌ 获取妙记媒体失败: %v\n", err)
		return
	}

	if media == nil {
		fmt.Printf("❌ 妙记媒体对象为空\n")
		return
	}

	if media.URL == "" {
		fmt.Printf("❌ 媒体文件URL为空\n")
		return
	}

	fmt.Printf("✅ 媒体文件URL: %s\n", media.URL)
	fmt.Printf("✅ 媒体类型: %s\n", media.MediaType)
	fmt.Printf("✅ 文件大小: %d bytes\n", media.FileSize)

	// 测试5: 获取转录文件
	fmt.Printf("\n=== 测试5: 获取转录文件 ===\n")
	transcript, err := feishuClient.GetMinuteTranscript(minuteToken)
	if err != nil {
		fmt.Printf("❌ 获取转录文件失败: %v\n", err)
	} else {
		fmt.Printf("✅ 转录文件获取成功，语言: %s, 片段数: %d\n", 
			transcript.Language, len(transcript.Segments))
	}

	fmt.Printf("\n=== 所有API测试完成 ===\n")
	fmt.Printf("如果所有测试都通过，说明API调用正常，问题可能在文件下载环节\n")
}