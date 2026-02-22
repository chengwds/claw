package channels

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/smallnest/goclaw/bus"
	"github.com/smallnest/goclaw/config"
	"github.com/smallnest/goclaw/internal/logger"

	lark "github.com/larksuite/oapi-sdk-go/v3"
	larkcore "github.com/larksuite/oapi-sdk-go/v3/core"
	"github.com/larksuite/oapi-sdk-go/v3/event/dispatcher"
	larkim "github.com/larksuite/oapi-sdk-go/v3/service/im/v1"
	larkws "github.com/larksuite/oapi-sdk-go/v3/ws"
	"go.uber.org/zap"
)

// FeishuChannel 飞书通道（长连接模式）
type FeishuChannel struct {
	*BaseChannelImpl
	appID             string
	appSecret         string
	encryptKey        string
	verificationToken string
	client            *lark.Client
	wsClient          *larkws.Client
	ctx               context.Context
	cancel            context.CancelFunc
}

// NewFeishuChannel 创建飞书通道
func NewFeishuChannel(cfg config.FeishuChannelConfig, bus *bus.MessageBus) (*FeishuChannel, error) {
	if cfg.AppID == "" || cfg.AppSecret == "" {
		return nil, fmt.Errorf("飞书应用ID和应用密钥是必需的"), fmt.Errorf("feishu app_id and app_secret are required")
	}

	client := lark.NewClient(cfg.AppID, cfg.AppSecret)

	baseCfg := BaseChannelConfig{
		Enabled:    cfg.Enabled,
		AllowedIDs: cfg.AllowedIDs,
	}

	return &FeishuChannel{
		BaseChannelImpl:   NewBaseChannelImpl("feishu", "default", baseCfg, bus),
		appID:             cfg.AppID,
		appSecret:         cfg.AppSecret,
		encryptKey:        cfg.EncryptKey,
		verificationToken: cfg.VerificationToken,
		client:            client,
	}, nil
}

// Start 启动飞书通道（长连接模式）
func (c *FeishuChannel) Start(ctx context.Context) error {
	if err := c.BaseChannelImpl.Start(ctx); err != nil {
		return err
	}

	logger.Info("Starting Feishu channel (long connection mode)", zap.String("app_id", c.appID))

	c.ctx, c.cancel = context.WithCancel(ctx)

	// 创建事件分发器
	eventHandler := dispatcher.NewEventDispatcher(c.encryptKey, c.verificationToken).
		OnP2MessageReceiveV1(c.onMessageReceive)

	// 创建长连接客户端
	c.wsClient = larkws.NewClient(c.appID, c.appSecret,
		larkws.WithEventHandler(eventHandler),
		larkws.WithLogLevel(larkcore.LogLevelInfo),
	)

	// 启动长连接客户端（后台运行；Start 通常会阻塞直到 ctx 取消）
	go c.runWebSocket(c.ctx)

	logger.Info("飞书长连接客户端已启动（异步）")
	logger.Info("Feishu long connection client started (async)")
	
	return nil
}

func (c *FeishuChannel) runWebSocket(ctx context.Context) {
	// 参考 QQ 通道的模式：出现错误则退避重连，ctx 取消则退出
	reconnectDelay := 1 * time.Second
	maxDelay := 60 * time.Second

	for {
		select {
		case <-ctx.Done():
			logger.Info("Feishu websocket client stopped by context")
			return
		default:
		}

		if c.wsClient == nil {
			logger.Warn("Feishu websocket client is nil, exiting websocket loop")
			return
		}

		// 注意：larkws.Client.Start 通常会在连接断开/异常或 ctx 取消时返回
		if err := c.wsClient.Start(ctx); err != nil {
			// ctx 取消时的错误不必反复刷日志
			if ctx.Err() != nil {
				logger.Info("Feishu websocket client exited", zap.Error(err))
				return
			}

			logger.Error("Feishu websocket client error, will retry",
				zap.Error(err),
				zap.Duration("retry_after", reconnectDelay),
			)
			time.Sleep(reconnectDelay)
			reconnectDelay *= 2
			if reconnectDelay > maxDelay {
				reconnectDelay = maxDelay
			}
			continue
		}

		// 正常退出（不太常见），避免紧循环
		reconnectDelay = 1 * time.Second
		time.Sleep(200 * time.Millisecond)
	}
}

// onMessageReceive 处理消息接收事件
func (c *FeishuChannel) onMessageReceive(ctx context.Context, event *larkim.P2MessageReceiveV1) error {
	// 获取消息内容
	message := event.Event.Message
	sender := event.Event.Sender

	// 获取发送者 ID
	senderID := ""
	if sender.SenderId != nil {
		// 飞书的 sender_id 可能是 user_id / open_id / union_id，取一个可用的即可
		if sender.SenderId.UserId != nil && *sender.SenderId.UserId != "" {
			senderID = *sender.SenderId.UserId
		} else if sender.SenderId.OpenId != nil && *sender.SenderId.OpenId != "" {
			senderID = *sender.SenderId.OpenId
		} else if sender.SenderId.UnionId != nil && *sender.SenderId.UnionId != "" {
			senderID = *sender.SenderId.UnionId
		}
	}

	if senderID == "" {
		// 仍然拿不到 senderID，多半是系统/机器人事件或字段发生变化；把关键字段打出来便于排查
		logger.Warn("Feishu message without sender ID",
			zap.Any("sender", sender),
			zap.Any("message", message),
		)
		return nil
	}

	// 检查权限
	if !c.IsAllowed(senderID) {
		logger.Debug("Feishu message from unauthorized sender", zap.String("sender_id", senderID))
		return nil
	}

	// 解析消息内容
	var contentText string
	if message.Content != nil {
		contentStr := *message.Content
		var contentJSON map[string]interface{}
		if err := json.Unmarshal([]byte(contentStr), &contentJSON); err == nil {
			if text, ok := contentJSON["text"].(string); ok {
				contentText = text
			} else if imageKey, ok := contentJSON["image_key"].(string); ok {
				contentText = fmt.Sprintf("[Image: %s]", imageKey)
			} else if fileKey, ok := contentJSON["file_key"].(string); ok {
				contentText = fmt.Sprintf("[File: %s]", fileKey)
			} else {
				contentText = contentStr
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

	if msgType != "text" {
		contentText = fmt.Sprintf("[%s] %s", msgType, contentText)
	}

	// 获取消息 ID 和聊天 ID
	msgID := ""
	if message.MessageId != nil {
		msgID = *message.MessageId
	}

	chatID := ""
	if message.ChatId != nil {
		chatID = *message.ChatId
	}

	chatType := ""
	if message.ChatType != nil {
		chatType = string(*message.ChatType)
	}

	// 构建入站消息
	msg := &bus.InboundMessage{
		ID:        msgID,
		Content:   contentText,
		SenderID:  senderID,
		ChatID:    chatID,
		Channel:   c.Name(),
		Timestamp: time.Now(),
		Metadata: map[string]interface{}{
			"chat_type": chatType,
			"msg_type":  msgType,
		},
	}

	_ = c.PublishInbound(ctx, msg)

	return nil
}


// Stop 停止飞书通道
func (c *FeishuChannel) Stop() error {
	logger.Info("Stopping Feishu channel")

	// 取消上下文，wsClient.Start() 会随 context 取消而退出
	if c.cancel != nil {
		c.cancel()
	}
	c.wsClient = nil

	return c.BaseChannelImpl.Stop()
}

// Send 发送消息
func (c *FeishuChannel) Send(msg *bus.OutboundMessage) error {
	// 构建 content JSON 对象，使用 json.Marshal 正确转义特殊字符
	contentMap := map[string]string{"text": msg.Content}
	contentBytes, err := json.Marshal(contentMap)
	if err != nil {
		return fmt.Errorf("failed to marshal content: %w", err)
	}

	// 构建请求
	req := larkim.NewCreateMessageReqBuilder().
		ReceiveIdType(larkim.ReceiveIdTypeChatId).
		Body(larkim.NewCreateMessageReqBodyBuilder().
			ReceiveId(msg.ChatID).
			MsgType(larkim.MsgTypeText).
			Content(string(contentBytes)).
			Build()).
		Build()

	// 发送消息
	resp, err := c.client.Im.Message.Create(context.Background(), req)
	if err != nil {
		return err
	}

	if !resp.Success() {
		return fmt.Errorf("feishu api error: %d %s", resp.Code, resp.Msg)
	}

	return nil
}
