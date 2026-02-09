package organizer

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/dhowden/tag"

	"gitmusic/internal/fileops"
	"gitmusic/internal/scanner"
)

// MoveTask 描述一个文件移动任务
type MoveTask struct {
	AbsPath    string // 源文件绝对路径
	FileName   string // 文件名
	Artist     string // 读取到的歌手名
	DestPath   string // 目标绝对路径
	RelDisplay string // 显示用：原路径 -> 目标路径
	Skip       bool   // 是否跳过（已在正确位置）
}

// OrganizePlan 整理计划
type OrganizePlan struct {
	RootDir    string      // 主文件夹
	Tasks      []*MoveTask // 所有移动任务
	MoveCount  int         // 需要移动的文件数
	SkipCount  int         // 跳过的文件数
	ErrorCount int         // 读取标签失败的文件数
	Errors     []string    // 错误信息
}

const unknownArtist = "未知歌手"

// ReadArtist 读取音频文件的歌手标签
func ReadArtist(absPath string) string {
	f, err := os.Open(absPath)
	if err != nil {
		return ""
	}
	defer f.Close()

	m, err := tag.ReadFrom(f)
	if err != nil {
		return ""
	}

	artist := strings.TrimSpace(m.Artist())
	return artist
}

// SanitizeArtistName 清理歌手名用作文件夹名（去掉不合法字符）
func SanitizeArtistName(artist string) string {
	if artist == "" {
		return unknownArtist
	}

	// Windows 文件名不允许的字符
	replacer := strings.NewReplacer(
		"\\", "_",
		"/", "_",
		":", "_",
		"*", "_",
		"?", "_",
		"\"", "_",
		"<", "_",
		">", "_",
		"|", "_",
	)
	name := replacer.Replace(artist)
	name = strings.TrimSpace(name)
	// 去掉末尾的点和空格（Windows 不允许）
	name = strings.TrimRight(name, ". ")

	if name == "" {
		return unknownArtist
	}
	return name
}

// BuildPlan 扫描文件夹并生成整理计划
func BuildPlan(rootDir string, extensions map[string]bool) (*OrganizePlan, error) {
	// 扫描所有音频文件
	scanResult, err := scanner.ScanDir(rootDir, extensions)
	if err != nil {
		return nil, fmt.Errorf("扫描失败: %w", err)
	}

	plan := &OrganizePlan{
		RootDir: scanResult.RootDir,
	}

	for _, fi := range scanResult.Files {
		task := &MoveTask{
			AbsPath:  fi.AbsPath,
			FileName: filepath.Base(fi.AbsPath),
		}

		// 读取歌手标签
		artist := ReadArtist(fi.AbsPath)
		if artist == "" {
			task.Artist = unknownArtist
			plan.ErrorCount++
		} else {
			task.Artist = artist
		}

		// 计算目标路径
		sanitizedArtist := SanitizeArtistName(task.Artist)
		destPath := filepath.Join(scanResult.RootDir, sanitizedArtist, task.FileName)

		// 检查是否已在正确位置
		// 标准化路径进行比较
		srcNorm := strings.ToLower(filepath.Clean(fi.AbsPath))
		dstNorm := strings.ToLower(filepath.Clean(destPath))

		if srcNorm == dstNorm {
			task.Skip = true
			task.DestPath = destPath
			task.RelDisplay = fmt.Sprintf("%s (已在正确位置)", fi.OrigPath)
			plan.SkipCount++
		} else {
			// 处理文件名冲突
			destPath = fileops.UniqueDestPath(destPath)
			task.DestPath = destPath
			task.Skip = false

			// 生成显示文本
			srcRel, _ := filepath.Rel(scanResult.RootDir, fi.AbsPath)
			dstRel, _ := filepath.Rel(scanResult.RootDir, destPath)
			task.RelDisplay = fmt.Sprintf("%s  →  %s", filepath.ToSlash(srcRel), filepath.ToSlash(dstRel))
			plan.MoveCount++
		}

		plan.Tasks = append(plan.Tasks, task)
	}

	return plan, nil
}

// ExecutePlan 执行整理计划
// progressFn: 回调(当前序号, 总数, 当前文件)
func ExecutePlan(plan *OrganizePlan, progressFn func(current, total int, file string)) error {
	total := plan.MoveCount
	current := 0
	var errors []string

	for _, task := range plan.Tasks {
		if task.Skip {
			continue
		}
		current++

		if progressFn != nil {
			progressFn(current, total, task.FileName)
		}

		if err := fileops.MoveFile(task.AbsPath, task.DestPath); err != nil {
			errors = append(errors, fmt.Sprintf("%s: %v", task.FileName, err))
			continue
		}
	}

	// 清理空文件夹
	cleaned, _ := fileops.CleanEmptyDirs(plan.RootDir)
	if cleaned > 0 && progressFn != nil {
		progressFn(total, total, fmt.Sprintf("清理了 %d 个空文件夹", cleaned))
	}

	if len(errors) > 0 {
		return fmt.Errorf("整理完成但有 %d 个错误:\n%s", len(errors), strings.Join(errors, "\n"))
	}
	return nil
}
