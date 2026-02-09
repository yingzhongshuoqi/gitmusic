package config

import (
	"encoding/json"
	"os"
	"path/filepath"
)

// Config 应用配置
type Config struct {
	// FolderPaths 上次使用的文件夹路径列表
	FolderPaths []string `json:"folder_paths"`
	// AudioExtensions 自定义音频扩展名（为空时使用默认值）
	AudioExtensions []string `json:"audio_extensions,omitempty"`
	// WindowWidth 窗口宽度
	WindowWidth float32 `json:"window_width,omitempty"`
	// WindowHeight 窗口高度
	WindowHeight float32 `json:"window_height,omitempty"`
}

const configFileName = "gitmusic_config.json"

// getConfigPath 获取配置文件路径
func getConfigPath() (string, error) {
	configDir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	appDir := filepath.Join(configDir, "GitMusic")
	if err := os.MkdirAll(appDir, 0755); err != nil {
		return "", err
	}
	return filepath.Join(appDir, configFileName), nil
}

// Load 从磁盘加载配置，文件不存在时返回默认配置
func Load() *Config {
	cfg := &Config{
		FolderPaths:  []string{"", ""},
		WindowWidth:  1000,
		WindowHeight: 700,
	}

	configPath, err := getConfigPath()
	if err != nil {
		return cfg
	}

	data, err := os.ReadFile(configPath)
	if err != nil {
		return cfg
	}

	if err := json.Unmarshal(data, cfg); err != nil {
		return cfg
	}

	// 确保至少有两个文件夹路径
	for len(cfg.FolderPaths) < 2 {
		cfg.FolderPaths = append(cfg.FolderPaths, "")
	}

	if cfg.WindowWidth < 600 {
		cfg.WindowWidth = 1000
	}
	if cfg.WindowHeight < 400 {
		cfg.WindowHeight = 700
	}

	return cfg
}

// Save 将配置保存到磁盘
func Save(cfg *Config) error {
	configPath, err := getConfigPath()
	if err != nil {
		return err
	}

	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}

	return os.WriteFile(configPath, data, 0644)
}

// GetExtensionsMap 将扩展名列表转为 map（用于 scanner）
func (c *Config) GetExtensionsMap() map[string]bool {
	if len(c.AudioExtensions) == 0 {
		return nil // 返回 nil 让 scanner 使用默认值
	}
	m := make(map[string]bool, len(c.AudioExtensions))
	for _, ext := range c.AudioExtensions {
		m[ext] = true
	}
	return m
}
