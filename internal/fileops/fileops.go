package fileops

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// DeleteFile 删除文件
func DeleteFile(absPath string) error {
	if _, err := os.Stat(absPath); os.IsNotExist(err) {
		return fmt.Errorf("文件不存在: %s", absPath)
	}
	if err := os.Remove(absPath); err != nil {
		return fmt.Errorf("删除文件失败: %w", err)
	}
	return nil
}

// RenameFile 重命名文件（仅改名，不移动目录）
// newName 只是文件名（不含路径），扩展名可选
func RenameFile(absPath string, newName string) (string, error) {
	if _, err := os.Stat(absPath); os.IsNotExist(err) {
		return "", fmt.Errorf("文件不存在: %s", absPath)
	}

	newName = strings.TrimSpace(newName)
	if newName == "" {
		return "", fmt.Errorf("新文件名不能为空")
	}

	dir := filepath.Dir(absPath)
	newPath := filepath.Join(dir, newName)

	// 检查目标是否已存在
	if _, err := os.Stat(newPath); err == nil {
		return "", fmt.Errorf("目标文件已存在: %s", newPath)
	}

	if err := os.Rename(absPath, newPath); err != nil {
		return "", fmt.Errorf("重命名失败: %w", err)
	}
	return newPath, nil
}

// MoveFile 移动文件到目标路径（自动创建目标目录）
func MoveFile(srcPath, dstPath string) error {
	if _, err := os.Stat(srcPath); os.IsNotExist(err) {
		return fmt.Errorf("源文件不存在: %s", srcPath)
	}

	// 创建目标目录
	dstDir := filepath.Dir(dstPath)
	if err := os.MkdirAll(dstDir, 0755); err != nil {
		return fmt.Errorf("创建目录失败 %s: %w", dstDir, err)
	}

	// 尝试 Rename（同盘瞬间完成）
	if err := os.Rename(srcPath, dstPath); err != nil {
		return fmt.Errorf("移动文件失败: %w", err)
	}
	return nil
}

// UniqueDestPath 生成不冲突的目标路径
// 如果 dstPath 已存在，自动加序号：歌曲(2).flac, 歌曲(3).flac ...
func UniqueDestPath(dstPath string) string {
	if _, err := os.Stat(dstPath); os.IsNotExist(err) {
		return dstPath
	}

	ext := filepath.Ext(dstPath)
	base := strings.TrimSuffix(dstPath, ext)

	for i := 2; i < 10000; i++ {
		candidate := fmt.Sprintf("%s(%d)%s", base, i, ext)
		if _, err := os.Stat(candidate); os.IsNotExist(err) {
			return candidate
		}
	}
	return dstPath
}

// CleanEmptyDirs 递归清理指定目录下的空子文件夹
func CleanEmptyDirs(rootDir string) (int, error) {
	cleaned := 0
	// 多轮清理，因为删除子目录后父目录可能变空
	for {
		found := false
		err := filepath.WalkDir(rootDir, func(path string, d os.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			if !d.IsDir() || path == rootDir {
				return nil
			}

			entries, err := os.ReadDir(path)
			if err != nil {
				return nil
			}
			if len(entries) == 0 {
				os.Remove(path)
				cleaned++
				found = true
			}
			return nil
		})
		if err != nil {
			return cleaned, err
		}
		if !found {
			break
		}
	}
	return cleaned, nil
}
