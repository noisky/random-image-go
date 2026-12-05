package image

// RawDocument 磁盘读取的原始 JSON 字节及其 SHA-256 内容摘要。
type RawDocument struct {
	Data []byte
	Hash [32]byte
}

// Repository 图片分组与防盗链配置的持久化抽象接口。
type Repository interface {
	DataDir() string
	GroupsDir() string
	RefererPath() string
	EnsureDirs() ([]string, error)
	ListGroupNames() ([]string, error)
	ReadGroupRaw(group string) (RawDocument, error)
	WriteGroup(group string, data Group) (RawDocument, error)
	DeleteGroup(group string) error
	ReadRefererRaw() (RawDocument, bool, error)
	WriteReferer(policy RefererPolicy) (RawDocument, error)
}
