package commands

import (
	"context"
	"nyxbot-go/internal/config"
	"nyxbot-go/internal/db"
	"nyxbot-go/internal/latam"

	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
)

type BotAPI interface {
	Raw() *whatsmeow.Client
	ReplyText(evt *events.Message, text string) error
	SendText(to types.JID, text string, mentions ...string) error
	React(evt *events.Message, emoji string)
	SendImage(to types.JID, data []byte, caption string, quoted *events.Message, mentions ...string) error
	SendVideo(to types.JID, data []byte, caption string, gifPlayback bool, quoted *events.Message, mentions ...string) error
	SendAudio(to types.JID, data []byte, ptt bool, quoted *events.Message) error
	SendAudioWithCard(to types.JID, data []byte, ptt bool, title, body, sourceURL, thumbURL string, thumb []byte, quoted *events.Message) error
	SendSticker(to types.JID, webpData []byte, quoted *events.Message) error
	SendStickerWithAudio(to types.JID, webpData, audioData []byte, isAnimated bool, quoted *events.Message) error
	SendDocument(to types.JID, data []byte, filename, mimetype, caption string, quoted *events.Message) error
	SendInteractiveListMenu(to types.JID, imgData []byte, body, footer, buttonTitle string, sections []MenuListSection, quoted *events.Message) error
	DeleteMessage(chat types.JID, sender types.JID, msgID types.MessageID) error
	GetGroupInfo(ctx context.Context, jid types.JID) (*types.GroupInfo, error)
	InvalidateGroupCache(jid types.JID)
	RemoveGroupParticipant(chat, user types.JID) error
	ResolvePN(jid types.JID) types.JID
	SynthesizeVoice(text string) ([]byte, error)
	AskGeminiWithMedia(prompt string, media []byte, mime string) (string, error)
	Restart()
}

type MenuListRow struct {
	Header      string `json:"header"`
	Title       string `json:"title"`
	Description string `json:"description"`
	ID          string `json:"id"`
}

// MenuListSection is a titled group of rows inside an interactive list button.
type MenuListSection struct {
	Title string        `json:"title"`
	Rows  []MenuListRow `json:"rows"`
}

type Context struct {
	Bot          BotAPI
	DB           *db.DB
	Config       *config.Config
	LATAM        *latam.Sync
	Registry     *Registry
	Event        *events.Message
	Message      *waE2E.Message
	From         types.JID
	Sender       types.JID
	PermSender   types.JID
	PushName     string
	IsGroup      bool
	IsDono       bool
	IsAdmin      bool
	IsSuperAdmin bool
	IsBotAdmin   bool
	IsVip        bool
	GroupInfo    *types.GroupInfo
	GroupName    string
	Prefix       string
	CmdName      string
	Args         []string
	Q            string
	Body         string
	// ScopeID is the chat this command runs in (group JID or PV counterpart).
	// Economy (coins, XP, level, wins) is isolated per scope.
	ScopeID string
}

func (c *Context) Reply(text string) error {
	return c.Bot.ReplyText(c.Event, text)
}

func (c *Context) React(emoji string) {
	c.Bot.React(c.Event, emoji)
}

func (c *Context) SendImage(data []byte, caption string, mentions ...string) error {
	return c.Bot.SendImage(c.From, data, caption, c.Event, mentions...)
}

func (c *Context) SendVideo(data []byte, caption string, gif bool, mentions ...string) error {
	return c.Bot.SendVideo(c.From, data, caption, gif, c.Event, mentions...)
}

func (c *Context) SendSticker(webp []byte) error {
	return c.Bot.SendSticker(c.From, webp, c.Event)
}

func (c *Context) SendStickerWithAudio(webp, audio []byte, isAnimated bool) error {
	return c.Bot.SendStickerWithAudio(c.From, webp, audio, isAnimated, c.Event)
}

func (c *Context) SendAudio(data []byte, ptt bool) error {
	return c.Bot.SendAudio(c.From, data, ptt, c.Event)
}

func (c *Context) SendAudioWithCard(data []byte, ptt bool, title, body, sourceURL, thumbURL string, thumb []byte) error {
	return c.Bot.SendAudioWithCard(c.From, data, ptt, title, body, sourceURL, thumbURL, thumb, c.Event)
}

func (c *Context) SendInteractiveListMenu(imgData []byte, body, footer, buttonTitle string, sections []MenuListSection) error {
	return c.Bot.SendInteractiveListMenu(c.From, imgData, body, footer, buttonTitle, sections, c.Event)
}

type Command struct {
	Name         string
	Aliases      []string
	Category     string
	Description  string
	Usage        string
	Cooldown     int
	Dono         bool
	Admin        bool
	NeedBotAdmin bool
	Premium      bool
	OnlyPv       bool
	OnlyGroup    bool
	// NoCooldown skips the per-user cooldown. Used by navigation commands
	// (menus) where several replies happen in a row.
	NoCooldown bool
	Execute    func(ctx *Context) error
}
