package scanner

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// DefaultAudioExtensions 默认支持的音频文件扩展名
var DefaultAudioExtensions = map[string]bool{
	".flac": true,
	".wav":  true,
	".ape":  true,
	".aiff": true,
	".aif":  true,
	".dsd":  true,
	".dsf":  true,
	".dff":  true,
	".wv":   true,
	".alac": true,
	".mp3":  true,
	".aac":  true,
	".ogg":  true,
	".wma":  true,
	".m4a":  true,
	".opus": true,
	".ac3":  true,
}

// FileInfo 存储单个文件的元信息
type FileInfo struct {
	RelPath  string    // 相对路径（使用 / 分隔符，小写化用于匹配）
	OrigPath string    // 原始相对路径（保留大小写，用于显示和复制）
	AbsPath  string    // 绝对路径
	Size     int64     // 文件大小（字节）
	ModTime  time.Time // 修改时间
}

// ScanResult 扫描结果
type ScanResult struct {
	RootDir string               // 扫描的根目录
	Files   map[string]*FileInfo // key: 小写相对路径, value: 文件信息
	Errors  []string             // 扫描过程中的错误
}

// ScanDir 递归扫描指定目录，返回所有匹配的音频文件索引
// rootDir: 要扫描的根目录
// extensions: 需要匹配的扩展名集合（nil 则使用默认）
func ScanDir(rootDir string, extensions map[string]bool) (*ScanResult, error) {
	// 验证目录是否存在
	info, err := os.Stat(rootDir)
	if err != nil {
		return nil, fmt.Errorf("无法访问目录 %s: %w", rootDir, err)
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("%s 不是一个目录", rootDir)
	}

	if extensions == nil {
		extensions = DefaultAudioExtensions
	}

	// 获取绝对路径，统一处理
	absRoot, err := filepath.Abs(rootDir)
	if err != nil {
		return nil, fmt.Errorf("无法获取绝对路径 %s: %w", rootDir, err)
	}

	result := &ScanResult{
		RootDir: absRoot,
		Files:   make(map[string]*FileInfo),
	}

	err = filepath.WalkDir(absRoot, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			result.Errors = append(result.Errors, fmt.Sprintf("访问 %s 失败: %v", path, err))
			if d != nil && d.IsDir() {
				return filepath.SkipDir // 无法访问的目录直接跳过
			}
			return nil // 继续扫描其他文件
		}

		// 跳过系统/隐藏目录
		if d.IsDir() {
			dirName := d.Name()
			if isSkippedDir(dirName) {
				return filepath.SkipDir
			}
			return nil
		}

		// 检查扩展名
		ext := strings.ToLower(filepath.Ext(path))
		if !extensions[ext] {
			return nil
		}

		// 计算相对路径
		relPath, err := filepath.Rel(absRoot, path)
		if err != nil {
			result.Errors = append(result.Errors, fmt.Sprintf("计算相对路径失败 %s: %v", path, err))
			return nil
		}

		// 统一使用 / 分隔符
		relPath = filepath.ToSlash(relPath)

		// 获取文件信息
		fileInfo, err := d.Info()
		if err != nil {
			result.Errors = append(result.Errors, fmt.Sprintf("获取文件信息失败 %s: %v", path, err))
			return nil
		}

		// 小写化作为匹配 key（Windows 文件系统不区分大小写）
		lowerRelPath := strings.ToLower(relPath)

		result.Files[lowerRelPath] = &FileInfo{
			RelPath:  lowerRelPath,
			OrigPath: relPath,
			AbsPath:  path,
			Size:     fileInfo.Size(),
			ModTime:  fileInfo.ModTime(),
		}

		return nil
	})

	if err != nil {
		return nil, fmt.Errorf("扫描目录 %s 失败: %w", absRoot, err)
	}

	return result, nil
}

// skippedDirs 需要跳过的系统/隐藏目录名（小写）
var skippedDirs = map[string]bool{
	"$recycle.bin":              true,
	"system volume information": true,
	".trash":                    true,
	".trash-1000":               true,
	".trashes":                  true,
	".spotlight-v100":           true,
	".fseventsd":                true,
	".ds_store":                 true,
	"thumbs.db":                 true,
	"desktop.ini":               true,
	".git":                      true,
}

// isSkippedDir 判断目录名是否应该跳过
func isSkippedDir(name string) bool {
	lower := strings.ToLower(name)
	if skippedDirs[lower] {
		return true
	}
	// 跳过以 $ 开头的系统目录（Windows 特有）
	if strings.HasPrefix(name, "$") {
		return true
	}
	// 跳过 .Trash-xxx 形式的目录（Linux/USB）
	if strings.HasPrefix(lower, ".trash-") {
		return true
	}
	return false
}

// FormatSize 将字节大小格式化为可读字符串
func FormatSize(bytes int64) string {
	const (
		KB = 1024
		MB = KB * 1024
		GB = MB * 1024
	)
	switch {
	case bytes >= GB:
		return fmt.Sprintf("%.2f GB", float64(bytes)/float64(GB))
	case bytes >= MB:
		return fmt.Sprintf("%.2f MB", float64(bytes)/float64(MB))
	case bytes >= KB:
		return fmt.Sprintf("%.2f KB", float64(bytes)/float64(KB))
	default:
		return fmt.Sprintf("%d B", bytes)
	}
}
