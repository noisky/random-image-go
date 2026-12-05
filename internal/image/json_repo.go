package image

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

const (
	// groupsDirName 图片分组子目录名。
	groupsDirName = "groups"
	// refererFileName 防盗链配置文件名。
	refererFileName = "referer.json"
)

// JSONRepository 基于本地目录与分组 JSON 文件的存储实现。
type JSONRepository struct {
	dataDir     string
	groupsDir   string
	refererPath string
}

// NewJSONRepository 创建基于指定数据根目录的 JSON 存储仓库。
func NewJSONRepository(dataDir string) *JSONRepository {
	cleanDir := filepath.Clean(strings.TrimSpace(dataDir))
	return &JSONRepository{
		dataDir:     cleanDir,
		groupsDir:   filepath.Join(cleanDir, groupsDirName),
		refererPath: filepath.Join(cleanDir, refererFileName),
	}
}

// DataDir 返回数据根目录路径。
func (r *JSONRepository) DataDir() string {
	return r.dataDir
}

// GroupsDir 返回图片分组 JSON 所在目录路径。
func (r *JSONRepository) GroupsDir() string {
	return r.groupsDir
}

// RefererPath 返回防盗链 JSON 配置文件路径。
func (r *JSONRepository) RefererPath() string {
	return r.refererPath
}

// EnsureDirs 确保数据根目录与分组子目录存在，并返回本次新建的目录列表。
func (r *JSONRepository) EnsureDirs() ([]string, error) {
	created := make([]string, 0, 2)
	for _, dir := range []string{r.dataDir, r.groupsDir} {
		if _, err := os.Stat(dir); err != nil {
			if !errors.Is(err, os.ErrNotExist) {
				return created, fmt.Errorf("stat dir %s: %w", dir, err)
			}
			if mkErr := os.MkdirAll(dir, 0o755); mkErr != nil {
				return created, fmt.Errorf("create dir %s: %w", dir, mkErr)
			}
			created = append(created, dir)
		}
	}
	return created, nil
}

// ListGroupNames 扫描分组目录并返回所有合法的分组名列表。
func (r *JSONRepository) ListGroupNames() ([]string, error) {
	entries, err := os.ReadDir(r.groupsDir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("read groups dir %s: %w", r.groupsDir, err)
	}

	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		fileName := entry.Name()
		// 忽略隐藏临时文件与非 .json 文件
		if strings.HasPrefix(fileName, ".") || strings.HasSuffix(strings.ToLower(fileName), ".tmp") {
			continue
		}
		if !strings.HasSuffix(fileName, ".json") {
			continue
		}
		group := strings.TrimSuffix(fileName, ".json")
		if !IsValidGroupName(group) {
			continue
		}
		names = append(names, group)
	}
	sort.Strings(names)
	return names, nil
}

// ReadGroupRaw 读取指定分组 JSON 原始字节并计算内容摘要。
func (r *JSONRepository) ReadGroupRaw(group string) (RawDocument, error) {
	if !IsValidGroupName(group) {
		return RawDocument{}, ErrInvalidGroupName
	}
	return readRawFile(r.groupPath(group))
}

// WriteGroup 将分组数据以原子替换方式持久化到对应 JSON 文件。
func (r *JSONRepository) WriteGroup(group string, data Group) (RawDocument, error) {
	if !IsValidGroupName(group) {
		return RawDocument{}, ErrInvalidGroupName
	}
	return writeAtomicJSON(r.groupPath(group), data)
}

// DeleteGroup 删除指定分组对应的 JSON 文件。
func (r *JSONRepository) DeleteGroup(group string) error {
	if !IsValidGroupName(group) {
		return ErrInvalidGroupName
	}
	err := os.Remove(r.groupPath(group))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("delete group file %s: %w", group, err)
	}
	return nil
}

// ReadRefererRaw 读取防盗链配置文件原始字节并指示文件是否存在。
func (r *JSONRepository) ReadRefererRaw() (RawDocument, bool, error) {
	doc, err := readRawFile(r.refererPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return RawDocument{}, false, nil
		}
		return RawDocument{}, false, err
	}
	return doc, true, nil
}

// WriteReferer 将防盗链策略以原子替换方式持久化到 referer.json。
func (r *JSONRepository) WriteReferer(policy RefererPolicy) (RawDocument, error) {
	return writeAtomicJSON(r.refererPath, policy)
}

// groupPath 返回指定分组对应的 JSON 文件完整路径。
func (r *JSONRepository) groupPath(group string) string {
	return filepath.Join(r.groupsDir, group+".json")
}

// readRawFile 读取文件内容并计算 SHA-256 摘要。
func readRawFile(path string) (RawDocument, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return RawDocument{}, err
	}
	return RawDocument{
		Data: data,
		Hash: sha256.Sum256(data),
	}, nil
}

// writeAtomicJSON 先写入同目录临时文件并落盘，再通过重命名原子覆盖目标文件。
func writeAtomicJSON(path string, v any) (RawDocument, error) {
	payload, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return RawDocument{}, fmt.Errorf("marshal json: %w", err)
	}
	payload = append(payload, '\n')

	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return RawDocument{}, fmt.Errorf("ensure dir %s: %w", dir, err)
	}

	tmpFile, err := os.CreateTemp(dir, "."+filepath.Base(path)+".*.tmp")
	if err != nil {
		return RawDocument{}, fmt.Errorf("create temp file: %w", err)
	}
	tmpPath := tmpFile.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()

	if _, err := tmpFile.Write(payload); err != nil {
		_ = tmpFile.Close()
		return RawDocument{}, fmt.Errorf("write temp file: %w", err)
	}
	if err := tmpFile.Sync(); err != nil {
		_ = tmpFile.Close()
		return RawDocument{}, fmt.Errorf("sync temp file: %w", err)
	}
	if err := tmpFile.Close(); err != nil {
		return RawDocument{}, fmt.Errorf("close temp file: %w", err)
	}
	if err := os.Rename(tmpPath, path); err != nil {
		return RawDocument{}, fmt.Errorf("rename temp file to %s: %w", path, err)
	}
	cleanup = false

	return RawDocument{
		Data: payload,
		Hash: sha256.Sum256(payload),
	}, nil
}
