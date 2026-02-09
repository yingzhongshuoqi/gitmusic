package duplicate

import (
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"gitmusic/internal/scanner"
)

// Mode 查重模式
type Mode int

const (
	ModeExact Mode = iota // 精确模式：文件名（去掉扩展名）完全一致
	ModeSmart             // 智能模式：规范化后比较核心歌名
)

// FileEntry 查重中的文件条目
type FileEntry struct {
	AbsPath  string    // 绝对路径
	RelPath  string    // 相对路径（显示用）
	FileName string    // 原始文件名（含扩展名）
	Size     int64     // 文件大小
	ModTime  time.Time // 修改时间
	MatchKey string    // 用于匹配的 key
}

// DuplicateGroup 一组重复文件
type DuplicateGroup struct {
	MatchKey string       // 匹配到的 key
	Files    []*FileEntry // 该组内所有重复文件
}

// DuplicateResult 查重结果
type DuplicateResult struct {
	Groups     []*DuplicateGroup // 所有重复组
	TotalDups  int               // 总重复文件数（每组内减 1 后求和）
	TotalFiles int               // 扫描的总文件数
}

// 正则表达式（编译一次复用）
var (
	// 匹配开头的序号：01. 01 - 01  (1) 等
	reLeadingNumber = regexp.MustCompile(`^\s*\d{1,3}\s*[\.\-\)\s]\s*`)
	// 匹配开头的 (1) [1] 形式
	reLeadingParen = regexp.MustCompile(`^\s*[\(\[]\d+[\)\]]\s*`)
	// 匹配括号内容：(Live) [Deluxe] 【高音质】
	reBrackets = regexp.MustCompile(`[\(\[\{【][^\)\]\}】]*[\)\]\}】]`)
	// 多个空格/下划线归一
	reSpaces = regexp.MustCompile(`[\s_]+`)
)

// NormalizeExact 精确模式规范化：只去掉扩展名，转小写
func NormalizeExact(fileName string) string {
	name := strings.TrimSuffix(fileName, filepath.Ext(fileName))
	return strings.ToLower(strings.TrimSpace(name))
}

// NormalizeSmart 智能模式规范化：去序号、去括号、提取歌名
func NormalizeSmart(fileName string) string {
	// 1. 去掉扩展名
	name := strings.TrimSuffix(fileName, filepath.Ext(fileName))

	// 2. 去掉开头序号
	name = reLeadingParen.ReplaceAllString(name, "")
	name = reLeadingNumber.ReplaceAllString(name, "")

	// 3. 去掉括号内容
	name = reBrackets.ReplaceAllString(name, "")

	// 4. 如果包含 " - "，取最后一段作为歌名（歌手 - 歌名 模式）
	if parts := strings.Split(name, " - "); len(parts) > 1 {
		name = parts[len(parts)-1]
	}

	// 5. 统一空格/下划线，转小写，去首尾空格
	name = reSpaces.ReplaceAllString(name, " ")
	name = strings.ToLower(strings.TrimSpace(name))

	return name
}

// FindDuplicates 在扫描结果中查找重复文件
func FindDuplicates(scanResult *scanner.ScanResult, mode Mode) *DuplicateResult {
	result := &DuplicateResult{
		TotalFiles: len(scanResult.Files),
	}

	// 按 matchKey 分组
	groups := make(map[string][]*FileEntry)

	for _, fi := range scanResult.Files {
		fileName := filepath.Base(fi.AbsPath)
		var matchKey string

		switch mode {
		case ModeExact:
			matchKey = NormalizeExact(fileName)
		case ModeSmart:
			matchKey = NormalizeSmart(fileName)
		}

		if matchKey == "" {
			continue
		}

		entry := &FileEntry{
			AbsPath:  fi.AbsPath,
			RelPath:  fi.OrigPath,
			FileName: fileName,
			Size:     fi.Size,
			ModTime:  fi.ModTime,
			MatchKey: matchKey,
		}

		groups[matchKey] = append(groups[matchKey], entry)
	}

	// 提取有重复的组（文件数 >= 2）
	for key, files := range groups {
		if len(files) >= 2 {
			group := &DuplicateGroup{
				MatchKey: key,
				Files:    files,
			}
			result.Groups = append(result.Groups, group)
			result.TotalDups += len(files) - 1 // 每组多出来的都是重复
		}
	}

	return result
}
