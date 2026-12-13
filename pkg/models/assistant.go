package models

// AssistantSettings stores encrypted instance configuration, never model-visible credentials.
type AssistantSettings struct {
	Id        int64  `xorm:"PK"`
	Encrypted string `xorm:"TEXT NOT NULL"`
}

// AssistantPreference stores only preferences explicitly requested by this user.
type AssistantPreference struct {
	Uid   int64  `xorm:"PK"`
	Notes string `xorm:"TEXT"`
}

// AssistantAttachment holds a bounded temporary upload; models see its reference only.
type AssistantAttachment struct {
	Id        string `xorm:"PK VARCHAR(64)" json:"id"`
	Uid       int64  `xorm:"INDEX" json:"-"`
	Name      string `xorm:"VARCHAR(255)" json:"name"`
	Encrypted string `xorm:"MEDIUMTEXT" json:"-"`
	Expires   int64  `xorm:"INDEX" json:"expires"`
}

type AssistantBinding struct {
	Id       string `xorm:"PK VARCHAR(64)" json:"id"`
	Uid      int64  `xorm:"INDEX NOT NULL" json:"-"`
	Channel  string `xorm:"VARCHAR(16)" json:"channel"`
	Tenant   string `xorm:"VARCHAR(128)" json:"-"`
	Sender   string `xorm:"VARCHAR(128)" json:"sender"`
	Timezone string `xorm:"VARCHAR(64)" json:"timezone"`
	Created  int64  `json:"created"`
}

type AssistantLinkCode struct {
	Hash     string `xorm:"PK VARCHAR(64)"`
	Uid      int64  `xorm:"INDEX NOT NULL"`
	Channel  string `xorm:"VARCHAR(16)"`
	Timezone string `xorm:"VARCHAR(64)"`
	Expires  int64
	Used     bool
}

// AssistantTask is both the durable inbox and the user-visible execution receipt.
type AssistantTask struct {
	Id             string `xorm:"PK VARCHAR(64)" json:"id"`
	EventKey       string `xorm:"UNIQUE VARCHAR(64) NOT NULL" json:"-"`
	Uid            int64  `xorm:"INDEX NOT NULL" json:"-"`
	Channel        string `xorm:"VARCHAR(16)" json:"channel"`
	Actor          string `xorm:"VARCHAR(64)" json:"-"`
	Session        string `xorm:"INDEX VARCHAR(128)" json:"session"`
	Timezone       string `xorm:"VARCHAR(64)" json:"timezone"`
	Input          string `xorm:"TEXT" json:"input"`
	Output         string `xorm:"TEXT" json:"output"`
	Status         string `xorm:"INDEX VARCHAR(16)" json:"status"`
	Messages       string `xorm:"TEXT" json:"-"`
	Auth           string `xorm:"TEXT" json:"-"`
	FollowTaskId   string `xorm:"VARCHAR(64)" json:"-"`
	RequireConfirm bool   `json:"-"`
	Media          string `xorm:"MEDIUMTEXT" json:"-"`
	ImportDraft    string `xorm:"MEDIUMTEXT" json:"-"`
	Draft          string `xorm:"MEDIUMTEXT" json:"-"`
	ResumeFrom     string `xorm:"VARCHAR(64)" json:"-"`
	Created        int64  `xorm:"INDEX" json:"created"`
	Updated        int64  `json:"updated"`
	ReplyPending   bool   `xorm:"INDEX" json:"-"`
	ReplyAttempts  int    `json:"-"`
	ReplyState     string `xorm:"VARCHAR(16)" json:"replyState,omitempty"`
	ReplyAt        int64  `json:"replyAt,omitempty"`
	ReplyError     string `xorm:"VARCHAR(96)" json:"replyError,omitempty"`
	NextReply      int64  `json:"-"`
	FileAttempts   int    `json:"-"`
}

type AssistantOperation struct {
	Id          string `xorm:"PK VARCHAR(64)" json:"id"`
	TaskId      string `xorm:"INDEX VARCHAR(64)" json:"taskId"`
	Uid         int64  `xorm:"INDEX NOT NULL" json:"-"`
	Name        string `xorm:"VARCHAR(64)" json:"name"`
	Description string `xorm:"-" json:"description"`
	Arguments   string `xorm:"TEXT" json:"arguments"`
	Snapshot    string `xorm:"VARCHAR(64)" json:"-"`
	Status      string `xorm:"VARCHAR(16)" json:"status"`
	Result      string `xorm:"TEXT" json:"result"`
	Delivered   bool   `json:"-"`
	Expires     int64  `json:"expires"`
	Created     int64  `json:"created"`
}
