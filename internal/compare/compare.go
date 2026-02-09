package compare

import (
	"gitmusic/internal/scanner"
	"sort"
)

// CopyTask 描述一个需要复制的任务
type CopyTask struct {
	SourceFile *scanner.FileInfo // 源文件信息
	SourceRoot string            // 源文件所在的根目录
	DestRoot   string            // 目标根目录
	RelPath    string            // 原始相对路径（保留大小写）
}

// DiffResult 对比结果
type DiffResult struct {
	// MissingFiles[i] 是第 i 个文件夹缺少的文件列表（需要复制过去的）
	MissingFiles [][]CopyTask
	// TotalCopySize 需要复制的总字节数
	TotalCopySize int64
	// TotalCopyCount 需要复制的总文件数
	TotalCopyCount int
}

// CompareFolders 对比多个文件夹的扫描结果，返回每个文件夹缺少的文件列表
// 逻辑：取所有文件夹中文件的并集，每个文件夹缺少的文件从第一个拥有该文件的文件夹复制
func CompareFolders(results []*scanner.ScanResult) *DiffResult {
	n := len(results)
	if n < 2 {
		return &DiffResult{MissingFiles: make([][]CopyTask, n)}
	}

	// 1. 构建全局文件并集：key -> 第一个拥有该文件的文件夹索引
	type fileSource struct {
		folderIdx int
		fileInfo  *scanner.FileInfo
	}
	globalFiles := make(map[string]*fileSource)

	for i, res := range results {
		for relPath, fi := range res.Files {
			if _, exists := globalFiles[relPath]; !exists {
				globalFiles[relPath] = &fileSource{
					folderIdx: i,
					fileInfo:  fi,
				}
			}
		}
	}

	// 2. 计算每个文件夹缺少的文件
	diff := &DiffResult{
		MissingFiles: make([][]CopyTask, n),
	}

	for i, res := range results {
		var missing []CopyTask
		for relPath, source := range globalFiles {
			if _, exists := res.Files[relPath]; !exists {
				task := CopyTask{
					SourceFile: source.fileInfo,
					SourceRoot: results[source.folderIdx].RootDir,
					DestRoot:   res.RootDir,
					RelPath:    source.fileInfo.OrigPath,
				}
				missing = append(missing, task)
				diff.TotalCopySize += source.fileInfo.Size
				diff.TotalCopyCount++
			}
		}
		// 按相对路径排序，输出更整齐
		sort.Slice(missing, func(a, b int) bool {
			return missing[a].RelPath < missing[b].RelPath
		})
		diff.MissingFiles[i] = missing
	}

	return diff
}
