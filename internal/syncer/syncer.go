package syncer

import (
	"context"
	"fmt"
	"gitmusic/internal/compare"
	"gitmusic/internal/scanner"
	"io"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// Progress 同步进度信息
type Progress struct {
	CurrentFile   string        // 当前正在复制的文件
	CurrentNum    int           // 当前是第几个文件
	TotalFiles    int           // 总文件数
	BytesCopied   int64         // 已复制的总字节数
	TotalBytes    int64         // 需要复制的总字节数
	CurrentCopied int64         // 当前文件已复制字节数
	CurrentTotal  int64         // 当前文件总字节数
	Speed         float64       // 实时速度（字节/秒）
	ETA           time.Duration // 预计剩余时间
	Elapsed       time.Duration // 已用时间
	Error         error         // 当前文件复制错误（nil 表示成功）
}

// ProgressCallback 进度回调函数
type ProgressCallback func(Progress)

// Syncer 文件同步器
type Syncer struct {
	bufSize        int
	callback       ProgressCallback
	mu             sync.Mutex
	lastReport     time.Time
	reportInterval time.Duration // 进度回调最小间隔，避免 GUI 刷新过于频繁拖慢速度
	startTime      time.Time     // 同步开始时间
}

// New 创建一个新的同步器
func New(callback ProgressCallback) *Syncer {
	return &Syncer{
		bufSize:        8 * 1024 * 1024, // 8MB 缓冲区，大幅提升传输速度
		callback:       callback,
		reportInterval: 200 * time.Millisecond, // 每 200ms 最多刷新一次进度
	}
}

// Execute 执行同步任务
// ctx: 用于取消操作
// diff: 对比结果
func (s *Syncer) Execute(ctx context.Context, diff *compare.DiffResult) error {
	// 收集所有复制任务
	var allTasks []compare.CopyTask
	for _, tasks := range diff.MissingFiles {
		allTasks = append(allTasks, tasks...)
	}

	if len(allTasks) == 0 {
		return nil
	}

	s.startTime = time.Now()
	totalFiles := len(allTasks)
	totalBytes := diff.TotalCopySize
	var bytesCopied int64
	var errors []string

	for i, task := range allTasks {
		// 检查是否取消
		select {
		case <-ctx.Done():
			return fmt.Errorf("同步已取消：已完成 %d/%d 个文件", i, totalFiles)
		default:
		}

		// 报告进度：开始复制
		if s.callback != nil {
			s.callback(s.buildProgress(task.RelPath, i+1, totalFiles, bytesCopied, totalBytes, 0, task.SourceFile.Size, nil))
		}

		// 执行复制
		copied, err := s.copyFile(ctx, task, bytesCopied, totalBytes, totalFiles, i+1)
		bytesCopied += copied

		if err != nil {
			errMsg := fmt.Sprintf("复制 %s 失败: %v", task.RelPath, err)
			errors = append(errors, errMsg)

			if s.callback != nil {
				s.callback(s.buildProgress(task.RelPath, i+1, totalFiles, bytesCopied, totalBytes, 0, 0, err))
			}
			continue
		}
	}

	if len(errors) > 0 {
		return fmt.Errorf("同步完成但有 %d 个错误:\n%s", len(errors), joinErrors(errors))
	}

	return nil
}

// copyFile 复制单个文件
func (s *Syncer) copyFile(ctx context.Context, task compare.CopyTask, bytesCopied, totalBytes int64, totalFiles, currentNum int) (int64, error) {
	srcPath := task.SourceFile.AbsPath
	dstPath := filepath.Join(task.DestRoot, filepath.FromSlash(task.RelPath))

	// 创建目标目录
	dstDir := filepath.Dir(dstPath)
	if err := os.MkdirAll(dstDir, 0755); err != nil {
		return 0, fmt.Errorf("创建目录 %s 失败: %w", dstDir, err)
	}

	// 打开源文件
	src, err := os.Open(srcPath)
	if err != nil {
		return 0, fmt.Errorf("打开源文件失败: %w", err)
	}
	defer src.Close()

	// 创建目标文件
	dst, err := os.Create(dstPath)
	if err != nil {
		return 0, fmt.Errorf("创建目标文件失败: %w", err)
	}
	defer dst.Close()

	// 带进度的复制（大缓冲 + 限频回调）
	buf := make([]byte, s.bufSize)
	var copied int64

	for {
		// 每个大块检查一次取消（8MB 一次，不会太频繁）
		select {
		case <-ctx.Done():
			dst.Close()
			os.Remove(dstPath)
			return copied, ctx.Err()
		default:
		}

		nr, readErr := src.Read(buf)
		if nr > 0 {
			nw, writeErr := dst.Write(buf[:nr])
			if writeErr != nil {
				return copied, fmt.Errorf("写入失败: %w", writeErr)
			}
			if nw != nr {
				return copied, fmt.Errorf("写入字节数不匹配: 预期 %d, 实际 %d", nr, nw)
			}
			copied += int64(nw)

			// 限频回调：避免每次写入都刷新 GUI 导致速度暴降
			if s.callback != nil {
				now := time.Now()
				if now.Sub(s.lastReport) >= s.reportInterval {
					s.lastReport = now
					s.callback(s.buildProgress(task.RelPath, currentNum, totalFiles,
						bytesCopied+copied, totalBytes, copied, task.SourceFile.Size, nil))
				}
			}
		}
		if readErr != nil {
			if readErr == io.EOF {
				break
			}
			return copied, fmt.Errorf("读取失败: %w", readErr)
		}
	}

	// 文件复制完毕，强制报告一次最终进度
	if s.callback != nil {
		s.callback(s.buildProgress(task.RelPath, currentNum, totalFiles,
			bytesCopied+copied, totalBytes, copied, task.SourceFile.Size, nil))
	}

	// 关闭目标文件并校验
	if err := dst.Close(); err != nil {
		return copied, fmt.Errorf("关闭目标文件失败: %w", err)
	}

	// 校验文件大小
	dstInfo, err := os.Stat(dstPath)
	if err != nil {
		return copied, fmt.Errorf("校验目标文件失败: %w", err)
	}
	if dstInfo.Size() != task.SourceFile.Size {
		os.Remove(dstPath)
		return copied, fmt.Errorf("文件大小不匹配: 源 %d 字节, 目标 %d 字节", task.SourceFile.Size, dstInfo.Size())
	}

	return copied, nil
}

// buildProgress 构建进度信息（自动计算速度和 ETA）
func (s *Syncer) buildProgress(file string, num, total int, bytesCopied, totalBytes, currentCopied, currentTotal int64, err error) Progress {
	elapsed := time.Since(s.startTime)
	var speed float64
	var eta time.Duration

	elapsedSec := elapsed.Seconds()
	if elapsedSec > 0.5 { // 至少 0.5 秒后才开始计算速度，避免初始值抖动
		speed = float64(bytesCopied) / elapsedSec
		if speed > 0 {
			remaining := totalBytes - bytesCopied
			eta = time.Duration(float64(remaining)/speed) * time.Second
		}
	}

	return Progress{
		CurrentFile:   file,
		CurrentNum:    num,
		TotalFiles:    total,
		BytesCopied:   bytesCopied,
		TotalBytes:    totalBytes,
		CurrentCopied: currentCopied,
		CurrentTotal:  currentTotal,
		Speed:         speed,
		ETA:           eta,
		Elapsed:       elapsed,
		Error:         err,
	}
}

// FormatSpeed 格式化速度为可读字符串
func FormatSpeed(bytesPerSec float64) string {
	const (
		KB = 1024.0
		MB = KB * 1024
		GB = MB * 1024
	)
	switch {
	case bytesPerSec >= GB:
		return fmt.Sprintf("%.1f GB/s", bytesPerSec/GB)
	case bytesPerSec >= MB:
		return fmt.Sprintf("%.1f MB/s", bytesPerSec/MB)
	case bytesPerSec >= KB:
		return fmt.Sprintf("%.1f KB/s", bytesPerSec/KB)
	default:
		return fmt.Sprintf("%.0f B/s", bytesPerSec)
	}
}

// FormatDuration 格式化时间为可读字符串
func FormatDuration(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	d = d.Round(time.Second)
	h := int(d.Hours())
	m := int(d.Minutes()) % 60
	s := int(d.Seconds()) % 60
	if h > 0 {
		return fmt.Sprintf("%d:%02d:%02d", h, m, s)
	}
	return fmt.Sprintf("%d:%02d", m, s)
}

// FormatSize 格式化文件大小
func FormatSize(bytes int64) string {
	return scanner.FormatSize(bytes)
}

func joinErrors(errs []string) string {
	result := ""
	for i, e := range errs {
		if i > 0 {
			result += "\n"
		}
		result += "  - " + e
	}
	return result
}
