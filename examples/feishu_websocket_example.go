// +build ignore

package main

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"os/signal"
	"syscall"
	"time"

	lark "github.com/larksuite/oapi-sdk-go/v3"
	larkcore "github.com/larksuite/oapi-sdk-go/v3/core"
	"github.com/larksuite/oapi-sdk-go/v3/event/dispatcher"
	larkim "github.com/larksuite/oapi-sdk-go/v3/service/im/v1"
	larkws "github.com/larksuite/oapi-sdk-go/v3/ws"
)

// ============================================================
// 简化版飞书长连接示例
// 用于理解飞书机器人如何通过 WebSocket 长连接接收消息
// ============================================================

// 配置 - 实际使用时从配置文件读取
type Config struct {
	AppID           string // 应用ID
	AppSecret       string // 应用密钥
	EncryptKey      string // 加密密钥（可选，用于解密事件消息）
	VerificationToken string // 验证令牌（用于验证回调请求）
}

// 全局 HTTP 客户端，用于发送消息
var httpClient *lark.Client
var targetChatID string // 目标聊天ID（从收到的消息中自动获取）

// 消息事件处理函数
func onMessageReceive(ctx context.Context, event *larkim.P2MessageReceiveV1) error {
	// 获取消息内容
	message := event.Event.Message
	sender := event.Event.Sender

	// 获取发送者 ID
	senderID := ""
	if sender.SenderId != nil {
		if sender.SenderId.UserId != nil && *sender.SenderId.UserId != "" {
			senderID = *sender.SenderId.UserId
		} else if sender.SenderId.OpenId != nil && *sender.SenderId.OpenId != "" {
			senderID = *sender.SenderId.OpenId
		}
	}

	// 解析消息内容
	var contentText string
	if message.Content != nil {
		contentStr := *message.Content
		var contentJSON map[string]interface{}
		if err := json.Unmarshal([]byte(contentStr), &contentJSON); err == nil {
			if text, ok := contentJSON["text"].(string); ok {
				contentText = text
			}
		} else {
			contentText = contentStr
		}
	}

	// 获取消息类型
	msgType := "text"
	if message.MessageType != nil {
		msgType = string(*message.MessageType)
	}

	// 获取聊天 ID
	chatID := ""
	if message.ChatId != nil {
		chatID = *message.ChatId
	}

	// 打印收到的消息
	log.Printf("========== 收到消息 ==========")
	log.Printf("发送者ID: %s", senderID)
	log.Printf("聊天ID: %s", chatID)
	log.Printf("消息类型: %s", msgType)
	log.Printf("内容: %s", contentText)
	log.Printf("================================")

	// 保存聊天ID，用于后续从终端发送消息
	if chatID != "" {
		targetChatID = chatID
		log.Printf("已更新目标聊天ID: %s (在终端输入消息可回复)", chatID)
	}

	// ============================================================
	// 自动回复消息
	// ============================================================
	// if httpClient != nil && chatID != "" {
	// 	replyText := fmt.Sprintf("我收到了你的消息: %s", contentText)
	// 	if err := sendMessage(httpClient, chatID, replyText); err != nil {
	// 		log.Printf("回复消息失败: %v", err)
	// 	} else {
	// 		log.Printf("已回复: %s", replyText)
	// 	}
	// }

	return nil
}

// 运行 WebSocket 长连接（带自动重连）
func runWebSocket(ctx context.Context, appID, appSecret, encryptKey, verificationToken string) {
	reconnectDelay := 1 * time.Second
	maxDelay := 60 * time.Second

	for {
		// 检查是否已取消
		select {
		case <-ctx.Done():
			log.Println("WebSocket 客户端已停止（上下文取消）")
			return
		default:
		}

		// 创建事件分发器
		eventHandler := dispatcher.NewEventDispatcher(encryptKey, verificationToken).
			OnP2MessageReceiveV1(onMessageReceive)

		// 创建 WebSocket 长连接客户端
		wsClient := larkws.NewClient(appID, appSecret,
			larkws.WithEventHandler(eventHandler),
			larkws.WithLogLevel(larkcore.LogLevelInfo),
		)

		log.Println("正在连接飞书 WebSocket 服务器...")

		// 启动长连接（会阻塞直到连接断开或上下文取消）
		if err := wsClient.Start(ctx); err != nil {
			// 如果是上下文取消导致的错误，直接退出
			if ctx.Err() != nil {
				log.Println("WebSocket 客户端已退出:", err)
				return
			}

			// 连接错误，等待后重连
			log.Printf("WebSocket 连接错误: %v, %.1f 秒后重连...", err, reconnectDelay.Seconds())
			time.Sleep(reconnectDelay)

			// 指数退避：延迟翻倍，上限 60 秒
			reconnectDelay *= 2
			if reconnectDelay > maxDelay {
				reconnectDelay = maxDelay
			}
			continue
		}

		// 连接正常断开，重置延迟
		reconnectDelay = 1 * time.Second
		log.Println("WebSocket 连接已断开，200ms 后重新连接...")
		time.Sleep(200 * time.Millisecond)
	}
}

// 发送文本消息示例
func sendMessage(client *lark.Client, chatID, text string) error {
	// 构建 content JSON
	contentMap := map[string]string{"text": text}
	contentBytes, _ := json.Marshal(contentMap)

	// 构建请求
	req := larkim.NewCreateMessageReqBuilder().
		ReceiveIdType(larkim.ReceiveIdTypeChatId).
		Body(larkim.NewCreateMessageReqBodyBuilder().
			ReceiveId(chatID).
			MsgType(larkim.MsgTypeText).
			Content(string(contentBytes)).
			Build()).
		Build()

	// 发送请求
	resp, err := client.Im.Message.Create(context.Background(), req)
	if err != nil {
		return err
	}

	if !resp.Success() {
		return fmt.Errorf("飞书 API 错误: %d %s", resp.Code, resp.Msg)
	}

	return nil
}

func main() {
	log.Println("========================================")
	log.Println("   飞书长连接模式示例")
	log.Println("========================================")

	// ============================================================
	// 步骤 1: 配置（实际使用时从环境变量或配置文件读取）
	// ============================================================
	config := Config{
		AppID:           os.Getenv("FEISHU_APP_ID"),
		AppSecret:       os.Getenv("FEISHU_APP_SECRET"),
		EncryptKey:      os.Getenv("FEISHU_ENCRYPT_KEY"),
		VerificationToken: os.Getenv("FEISHU_VERIFICATION_TOKEN"),
	}

	// 验证配置
	if config.AppID == "" || config.AppSecret == "" {
		log.Fatal("错误: 请设置环境变量 FEISHU_APP_ID 和 FEISHU_APP_SECRET")
	}

	log.Printf("应用ID: %s", config.AppID)

	// ============================================================
	// 步骤 2: 创建 HTTP 客户端（用于调用 Open API 发送消息）
	// ============================================================
	httpClient = lark.NewClient(config.AppID, config.AppSecret)

	// ============================================================
	// 步骤 3: 创建可取消的上下文（用于控制程序生命周期）
	// ============================================================
	ctx, cancel := context.WithCancel(context.Background())

	// ============================================================
	// 步骤 4: 在后台 goroutine 中启动 WebSocket 长连接
	// ============================================================
	go runWebSocket(ctx, config.AppID, config.AppSecret, config.EncryptKey, config.VerificationToken)

	log.Println("飞书长连接客户端已启动（异步）")
	log.Println("正在等待消息... (在飞书给机器人发消息，或在下方输入消息)")
	log.Println("提示: 先在飞书发一条消息，程序会记录聊天ID，然后才能在终端发送")

	// ============================================================
	// 步骤 5: 启动终端输入监听（后台运行）
	// ============================================================
	go func() {
		reader := bufio.NewReader(os.Stdin)
		for {
			fmt.Print("终端输入 > ")
			text, err := reader.ReadString('\n')
			if err != nil {
				continue
			}
			text = text[:len(text)-1] // 去掉换行符
			if text == "" {
				continue
			}

			if targetChatID == "" {
				log.Println("错误: 还没有收到过消息，请在飞书先给机器人发一条消息")
				continue
			}

			if err := sendMessage(httpClient, targetChatID, text); err != nil {
				log.Printf("发送消息失败: %v", err)
			} else {
				log.Printf("已发送: %s", text)
			}
		}
	}()

	// ============================================================
	// 步骤 5: 等待退出信号
	// ============================================================
	// 监听系统信号
	sigChan := make(chan os.Signal, 1)
	signal.Notify(sigChan, syscall.SIGINT, syscall.SIGTERM)

	// 阻塞直到收到退出信号
	<-sigChan
	log.Println("收到退出信号，正在关闭...")

	// 取消上下文，WebSocket 连接会自动断开
	cancel()

	// 等待一下让 goroutine 优雅退出
	time.Sleep(1 * time.Second)
	log.Println("程序已退出")
}
