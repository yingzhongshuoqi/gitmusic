package ui

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/app"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/layout"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"gitmusic/internal/compare"
	"gitmusic/internal/config"
	"gitmusic/internal/scanner"
	"gitmusic/internal/syncer"
)

// App 主应用
type App struct {
	fyneApp fyne.App
	window  fyne.Window
	cfg     *config.Config

	// 文件夹选择
	folderEntries []*widget.Entry
	folderBox     *fyne.Container

	// 操作按钮
	scanBtn  *widget.Button
	syncBtn  *widget.Button
	addBtn   *widget.Button
	cancelBtn *widget.Button

	// 差异列表
	diffData    [][]compare.CopyTask
	diffListBox *fyne.Container

	// 进度
	progressBar   *widget.ProgressBar
	progressLabel *widget.Label

	// 日志
	logEntry *widget.Entry

	// 状态
	mu        sync.Mutex
	scanning  bool
	syncing   bool
	cancelFn  context.CancelFunc
	diffResult *compare.DiffResult
}

// NewApp 创建主应用
func NewApp() *App {
	a := &App{
		cfg: config.Load(),
	}
	return a
}

// Run 启动应用
func (a *App) Run() {
	a.fyneApp = app.New()
	a.window = a.fyneApp.NewWindow("GitMusic - 音乐文件同步工具")
	a.window.SetOnClosed(func() {
		a.saveConfig()
	})

	a.buildUI()

	a.window.Resize(fyne.NewSize(a.cfg.WindowWidth, a.cfg.WindowHeight))
	a.window.CenterOnScreen()
	a.window.ShowAndRun()
}

func (a *App) buildUI() {
	// ===== 顶部：文件夹选择区 =====
	a.folderBox = container.NewVBox()
	a.folderEntries = nil

	for _, path := range a.cfg.FolderPaths {
		a.addFolderRow(path)
	}
	if len(a.folderEntries) < 2 {
		for len(a.folderEntries) < 2 {
			a.addFolderRow("")
		}
	}

	a.addBtn = widget.NewButtonWithIcon("添加文件夹", theme.ContentAddIcon(), func() {
		a.addFolderRow("")
	})

	folderSection := container.NewVBox(
		widget.NewLabelWithStyle("同步文件夹", fyne.TextAlignLeading, fyne.TextStyle{Bold: true}),
		a.folderBox,
		a.addBtn,
		widget.NewSeparator(),
	)

	// ===== 中部：操作按钮 =====
	a.scanBtn = widget.NewButtonWithIcon("扫描对比", theme.SearchIcon(), a.onScan)
	a.scanBtn.Importance = widget.HighImportance

	a.syncBtn = widget.NewButtonWithIcon("开始同步", theme.MailSendIcon(), a.onSync)
	a.syncBtn.Importance = widget.SuccessImportance
	a.syncBtn.Disable()

	a.cancelBtn = widget.NewButtonWithIcon("取消", theme.CancelIcon(), a.onCancel)
	a.cancelBtn.Disable()

	btnRow := container.NewHBox(
		a.scanBtn,
		a.syncBtn,
		layout.NewSpacer(),
		a.cancelBtn,
	)

	// ===== 中部：差异预览区 =====
	a.diffListBox = container.NewVBox(
		widget.NewLabel("点击 \"扫描对比\" 查看文件差异..."),
	)
	diffScroll := container.NewScroll(a.diffListBox)
	diffScroll.SetMinSize(fyne.NewSize(0, 250))

	// ===== 底部：进度条 =====
	a.progressBar = widget.NewProgressBar()
	a.progressLabel = widget.NewLabel("就绪")

	progressSection := container.NewVBox(
		a.progressLabel,
		a.progressBar,
	)

	// ===== 底部：日志区 =====
	a.logEntry = widget.NewMultiLineEntry()
	a.logEntry.Wrapping = fyne.TextWrapWord
	a.logEntry.Disable() // 只读
	a.logEntry.SetMinRowsVisible(6)

	logSection := container.NewVBox(
		widget.NewLabelWithStyle("日志", fyne.TextAlignLeading, fyne.TextStyle{Bold: true}),
		a.logEntry,
	)

	// ===== 组装 =====
	content := container.NewVBox(
		folderSection,
		btnRow,
		widget.NewSeparator(),
		widget.NewLabelWithStyle("差异预览", fyne.TextAlignLeading, fyne.TextStyle{Bold: true}),
	)

	// 使用 Border 布局：顶部固定，底部固定，中间差异列表自适应
	mainLayout := container.NewBorder(
		content,           // top
		container.NewVBox( // bottom
			widget.NewSeparator(),
			progressSection,
			logSection,
		),
		nil, // left
		nil, // right
		diffScroll, // center
	)

	a.window.SetContent(mainLayout)
}

// addFolderRow 添加一行文件夹选择
func (a *App) addFolderRow(initialPath string) {
	idx := len(a.folderEntries)
	entry := widget.NewEntry()
	entry.SetPlaceHolder(fmt.Sprintf("文件夹 %d 路径...", idx+1))
	entry.SetText(initialPath)

	browseBtn := widget.NewButtonWithIcon("浏览", theme.FolderOpenIcon(), func() {
		dialog.ShowFolderOpen(func(dir fyne.ListableURI, err error) {
			if err != nil {
				dialog.ShowError(err, a.window)
				return
			}
			if dir == nil {
				return
			}
			entry.SetText(dir.Path())
		}, a.window)
	})

	removeBtn := widget.NewButtonWithIcon("", theme.DeleteIcon(), nil)

	capturedIdx := idx
	removeBtn.OnTapped = func() {
		if len(a.folderEntries) <= 2 {
			dialog.ShowInformation("提示", "至少需要保留两个文件夹", a.window)
			return
		}
		a.removeFolderRow(capturedIdx)
	}

	row := container.NewBorder(nil, nil, nil,
		container.NewHBox(browseBtn, removeBtn),
		entry,
	)

	a.folderEntries = append(a.folderEntries, entry)
	a.folderBox.Add(row)
}

// removeFolderRow 移除指定的文件夹行
func (a *App) removeFolderRow(idx int) {
	if idx < 0 || idx >= len(a.folderEntries) {
		return
	}

	// 重建整个文件夹选择区
	paths := a.getFolderPaths()
	paths = append(paths[:idx], paths[idx+1:]...)

	a.folderEntries = nil
	a.folderBox.RemoveAll()

	for _, p := range paths {
		a.addFolderRow(p)
	}
}

// getFolderPaths 获取所有文件夹路径
func (a *App) getFolderPaths() []string {
	paths := make([]string, len(a.folderEntries))
	for i, e := range a.folderEntries {
		paths[i] = strings.TrimSpace(e.Text)
	}
	return paths
}

// log 输出日志
func (a *App) log(format string, args ...interface{}) {
	msg := fmt.Sprintf("[%s] %s\n", time.Now().Format("15:04:05"), fmt.Sprintf(format, args...))
	a.logEntry.Enable()
	a.logEntry.SetText(a.logEntry.Text + msg)
	a.logEntry.Disable()
	// 滚动到底部
	a.logEntry.CursorRow = len(strings.Split(a.logEntry.Text, "\n"))
}

// onScan 扫描对比
func (a *App) onScan() {
	a.mu.Lock()
	if a.scanning || a.syncing {
		a.mu.Unlock()
		return
	}
	a.scanning = true
	a.mu.Unlock()

	a.scanBtn.Disable()
	a.syncBtn.Disable()
	a.progressBar.SetValue(0)
	a.progressLabel.SetText("正在扫描...")

	paths := a.getFolderPaths()

	// 验证路径
	var validPaths []string
	for _, p := range paths {
		if p != "" {
			validPaths = append(validPaths, p)
		}
	}
	if len(validPaths) < 2 {
		dialog.ShowInformation("提示", "请至少选择两个有效的文件夹路径", a.window)
		a.scanBtn.Enable()
		a.mu.Lock()
		a.scanning = false
		a.mu.Unlock()
		return
	}

	a.log("开始扫描 %d 个文件夹...", len(validPaths))

	go func() {
		defer func() {
			a.mu.Lock()
			a.scanning = false
			a.mu.Unlock()
			a.scanBtn.Enable()
		}()

		extensions := a.cfg.GetExtensionsMap()
		var results []*scanner.ScanResult
		var scanErrors []string

		for i, p := range validPaths {
			a.progressLabel.SetText(fmt.Sprintf("正在扫描文件夹 %d/%d: %s", i+1, len(validPaths), p))
			a.progressBar.SetValue(float64(i) / float64(len(validPaths)))

			result, err := scanner.ScanDir(p, extensions)
			if err != nil {
				scanErrors = append(scanErrors, fmt.Sprintf("文件夹 %s: %v", p, err))
				a.log("扫描失败: %s - %v", p, err)
				continue
			}
			a.log("扫描完成: %s - 找到 %d 个音频文件", p, len(result.Files))
			for _, e := range result.Errors {
				a.log("  警告: %s", e)
			}
			results = append(results, result)
		}

		if len(scanErrors) > 0 {
			a.log("扫描出错: %s", strings.Join(scanErrors, "; "))
		}

		if len(results) < 2 {
			a.progressLabel.SetText("扫描失败：有效文件夹不足")
			dialog.ShowError(fmt.Errorf("成功扫描的文件夹不足2个，无法对比"), a.window)
			return
		}

		// 对比差异
		a.progressLabel.SetText("正在对比差异...")
		a.progressBar.SetValue(0.9)
		diff := compare.CompareFolders(results)

		a.mu.Lock()
		a.diffResult = diff
		a.mu.Unlock()

		// 更新差异预览
		a.updateDiffView(results, diff)

		a.progressBar.SetValue(1)
		if diff.TotalCopyCount == 0 {
			a.progressLabel.SetText("扫描完成：所有文件夹已同步，无需操作")
			a.log("所有文件夹已同步，无需复制任何文件")
		} else {
			a.progressLabel.SetText(fmt.Sprintf("扫描完成：需要复制 %d 个文件 (%s)",
				diff.TotalCopyCount, scanner.FormatSize(diff.TotalCopySize)))
			a.syncBtn.Enable()
			a.log("对比完成：需要复制 %d 个文件，总计 %s",
				diff.TotalCopyCount, scanner.FormatSize(diff.TotalCopySize))
		}
	}()
}

// updateDiffView 更新差异预览区
func (a *App) updateDiffView(results []*scanner.ScanResult, diff *compare.DiffResult) {
	a.diffListBox.RemoveAll()

	if diff.TotalCopyCount == 0 {
		a.diffListBox.Add(widget.NewLabelWithStyle(
			"所有文件夹已完全同步，无差异！",
			fyne.TextAlignCenter,
			fyne.TextStyle{Bold: true},
		))
		return
	}

	for i, tasks := range diff.MissingFiles {
		if len(tasks) == 0 {
			continue
		}

		// 文件夹标题
		header := widget.NewLabelWithStyle(
			fmt.Sprintf("▶ %s 缺少 %d 个文件：", results[i].RootDir, len(tasks)),
			fyne.TextAlignLeading,
			fyne.TextStyle{Bold: true},
		)
		a.diffListBox.Add(header)

		// 文件列表（最多显示 200 条，避免 GUI 卡顿）
		showCount := len(tasks)
		if showCount > 200 {
			showCount = 200
		}
		for j := 0; j < showCount; j++ {
			task := tasks[j]
			label := widget.NewLabel(fmt.Sprintf("  %s  (%s)",
				task.RelPath, scanner.FormatSize(task.SourceFile.Size)))
			a.diffListBox.Add(label)
		}
		if len(tasks) > 200 {
			a.diffListBox.Add(widget.NewLabel(fmt.Sprintf("  ... 还有 %d 个文件未显示", len(tasks)-200)))
		}
		a.diffListBox.Add(widget.NewSeparator())
	}
}

// onSync 执行同步
func (a *App) onSync() {
	a.mu.Lock()
	if a.syncing || a.diffResult == nil {
		a.mu.Unlock()
		return
	}
	a.syncing = true
	diff := a.diffResult
	a.mu.Unlock()

	// 确认对话框
	dialog.ShowConfirm("确认同步",
		fmt.Sprintf("即将复制 %d 个文件 (%s)，是否继续？",
			diff.TotalCopyCount, scanner.FormatSize(diff.TotalCopySize)),
		func(confirmed bool) {
			if !confirmed {
				a.mu.Lock()
				a.syncing = false
				a.mu.Unlock()
				return
			}
			a.doSync(diff)
		}, a.window)
}

func (a *App) doSync(diff *compare.DiffResult) {
	ctx, cancel := context.WithCancel(context.Background())
	a.mu.Lock()
	a.cancelFn = cancel
	a.mu.Unlock()

	a.scanBtn.Disable()
	a.syncBtn.Disable()
	a.cancelBtn.Enable()
	a.progressBar.SetValue(0)

	a.log("开始同步...")
	syncStart := time.Now()

	go func() {
		defer func() {
			cancel()
			a.mu.Lock()
			a.syncing = false
			a.cancelFn = nil
			a.mu.Unlock()
			a.scanBtn.Enable()
			a.cancelBtn.Disable()
		}()

		s := syncer.New(func(p syncer.Progress) {
			if p.TotalBytes > 0 {
				a.progressBar.SetValue(float64(p.BytesCopied) / float64(p.TotalBytes))
			}

			// 构建进度文本：[文件进度] 速度 | 剩余时间 | 当前文件名
			speedStr := ""
			etaStr := ""
			if p.Speed > 0 {
				speedStr = syncer.FormatSpeed(p.Speed)
				etaStr = syncer.FormatDuration(p.ETA)
			}

			if speedStr != "" {
				a.progressLabel.SetText(fmt.Sprintf("[%d/%d]  %s  |  剩余 %s  |  %s",
					p.CurrentNum, p.TotalFiles, speedStr, etaStr, p.CurrentFile))
			} else {
				a.progressLabel.SetText(fmt.Sprintf("[%d/%d]  %s",
					p.CurrentNum, p.TotalFiles, p.CurrentFile))
			}

			if p.Error != nil {
				a.log("复制失败: %s - %v", p.CurrentFile, p.Error)
			}
		})

		err := s.Execute(ctx, diff)
		if err != nil {
			a.progressLabel.SetText("同步出错: " + err.Error())
			a.log("同步出错: %v", err)
			dialog.ShowError(err, a.window)
		} else {
			elapsed := time.Since(syncStart)
			a.progressBar.SetValue(1)
			a.progressLabel.SetText(fmt.Sprintf("同步完成！耗时 %s", syncer.FormatDuration(elapsed)))
			a.log("同步完成！共复制 %d 个文件 (%s)，耗时 %s",
				diff.TotalCopyCount, scanner.FormatSize(diff.TotalCopySize), syncer.FormatDuration(elapsed))
			dialog.ShowInformation("完成",
				fmt.Sprintf("所有文件已同步完成！\n共 %d 个文件，耗时 %s",
					diff.TotalCopyCount, syncer.FormatDuration(elapsed)), a.window)
		}
	}()
}

// onCancel 取消同步
func (a *App) onCancel() {
	a.mu.Lock()
	if a.cancelFn != nil {
		a.cancelFn()
		a.log("用户取消同步操作")
	}
	a.mu.Unlock()
}

// saveConfig 保存配置
func (a *App) saveConfig() {
	a.cfg.FolderPaths = a.getFolderPaths()
	size := a.window.Canvas().Size()
	if size.Width > 0 {
		a.cfg.WindowWidth = size.Width
	}
	if size.Height > 0 {
		a.cfg.WindowHeight = size.Height
	}
	if err := config.Save(a.cfg); err != nil {
		fmt.Printf("保存配置失败: %v\n", err)
	}
}
