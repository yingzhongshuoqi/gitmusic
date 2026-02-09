package ui

import (
	"context"
	"fmt"
	"path/filepath"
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
	"gitmusic/internal/duplicate"
	"gitmusic/internal/fileops"
	"gitmusic/internal/scanner"
	"gitmusic/internal/syncer"
)

// ========== App 主结构 ==========

type App struct {
	fyneApp fyne.App
	window  fyne.Window
	cfg     *config.Config

	// 侧边栏
	navList   *widget.List
	navIndex  int
	pageStack *fyne.Container // 用于页面切换

	// 三个页面容器
	syncPage      fyne.CanvasObject
	extractPage   fyne.CanvasObject
	duplicatePage fyne.CanvasObject

	// 公共底部
	progressBar   *widget.ProgressBar
	progressLabel *widget.Label
	logEntry      *widget.Entry

	// ===== 同步页面状态 =====
	syncFolderEntries []*widget.Entry
	syncFolderBox     *fyne.Container
	syncScanBtn       *widget.Button
	syncStartBtn      *widget.Button
	syncCancelBtn     *widget.Button
	syncDiffBox       *fyne.Container
	syncDiffResult    *compare.DiffResult

	// ===== 取出页面状态 =====
	extFolderEntry *widget.Entry
	extScanBtn     *widget.Button
	extStartBtn    *widget.Button
	extPreviewBox  *fyne.Container
	extFiles       []*scanner.FileInfo // 需要移动的文件列表
	extRootDir     string              // 目标根目录

	// ===== 查重页面状态 =====
	dupFolderEntry *widget.Entry
	dupModeSelect  *widget.RadioGroup
	dupScanBtn     *widget.Button
	dupResultBox   *fyne.Container
	dupResult      *duplicate.DuplicateResult

	// 全局状态
	mu       sync.Mutex
	busy     bool
	cancelFn context.CancelFunc
}

func NewApp() *App {
	return &App{cfg: config.Load()}
}

func (a *App) Run() {
	a.fyneApp = app.New()
	a.window = a.fyneApp.NewWindow("GitMusic - 音乐文件管理工具")
	a.window.SetOnClosed(func() { a.saveConfig() })
	a.buildUI()
	a.window.Resize(fyne.NewSize(a.cfg.WindowWidth, a.cfg.WindowHeight))
	a.window.CenterOnScreen()
	a.window.ShowAndRun()
}

// ========== 主布局 ==========

func (a *App) buildUI() {
	// 构建三个页面
	a.syncPage = a.buildSyncPage()
	a.extractPage = a.buildExtractPage()
	a.duplicatePage = a.buildDuplicatePage()

	// 页面栈（默认显示同步页面）
	a.pageStack = container.NewStack(a.syncPage)

	// 侧边栏导航
	navItems := []string{"同步", "取出", "查重"}
	a.navList = widget.NewList(
		func() int { return len(navItems) },
		func() fyne.CanvasObject {
			return widget.NewLabel("模板")
		},
		func(id widget.ListItemID, obj fyne.CanvasObject) {
			obj.(*widget.Label).SetText(navItems[id])
		},
	)
	a.navList.OnSelected = func(id widget.ListItemID) {
		a.switchPage(id)
	}
	a.navList.Select(0)

	navContainer := container.NewStack(a.navList)
	navContainer.Resize(fyne.NewSize(100, 0))

	// 底部公共区域
	a.progressBar = widget.NewProgressBar()
	a.progressLabel = widget.NewLabel("就绪")
	a.logEntry = widget.NewMultiLineEntry()
	a.logEntry.Wrapping = fyne.TextWrapWord
	a.logEntry.Disable()
	a.logEntry.SetMinRowsVisible(5)

	bottomSection := container.NewVBox(
		widget.NewSeparator(),
		a.progressLabel,
		a.progressBar,
		widget.NewLabelWithStyle("日志", fyne.TextAlignLeading, fyne.TextStyle{Bold: true}),
		a.logEntry,
	)

	// 右侧 = 页面 + 底部
	rightSide := container.NewBorder(nil, bottomSection, nil, nil, a.pageStack)

	// 左右分割
	split := container.NewHSplit(navContainer, rightSide)
	split.Offset = 0.08 // 侧边栏占约 8%

	a.window.SetContent(split)
}

func (a *App) switchPage(id int) {
	a.navIndex = id
	a.pageStack.RemoveAll()
	switch id {
	case 0:
		a.pageStack.Add(a.syncPage)
	case 1:
		a.pageStack.Add(a.extractPage)
	case 2:
		a.pageStack.Add(a.duplicatePage)
	}
	a.pageStack.Refresh()
}

// ========== 公共工具方法 ==========

func (a *App) log(format string, args ...interface{}) {
	msg := fmt.Sprintf("[%s] %s\n", time.Now().Format("15:04:05"), fmt.Sprintf(format, args...))
	a.logEntry.Enable()
	a.logEntry.SetText(a.logEntry.Text + msg)
	a.logEntry.Disable()
	a.logEntry.CursorRow = len(strings.Split(a.logEntry.Text, "\n"))
}

func (a *App) setBusy(busy bool) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	if busy && a.busy {
		return false // 已有操作在进行
	}
	a.busy = busy
	return true
}

func (a *App) saveConfig() {
	a.cfg.FolderPaths = a.getSyncFolderPaths()
	size := a.window.Canvas().Size()
	if size.Width > 0 {
		a.cfg.WindowWidth = size.Width
	}
	if size.Height > 0 {
		a.cfg.WindowHeight = size.Height
	}
	config.Save(a.cfg)
}

// makeFileActionRow 创建一个带文件操作按钮的行（通用：所有页面都用）
func (a *App) makeFileActionRow(absPath string, displayText string, onChanged func()) fyne.CanvasObject {
	label := widget.NewLabel(displayText)
	label.Wrapping = fyne.TextWrapOff

	delBtn := widget.NewButtonWithIcon("", theme.DeleteIcon(), func() {
		dialog.ShowConfirm("确认删除",
			fmt.Sprintf("确定要删除文件吗？\n%s\n\n此操作不可恢复！", filepath.Base(absPath)),
			func(ok bool) {
				if !ok {
					return
				}
				if err := fileops.DeleteFile(absPath); err != nil {
					a.log("删除失败: %v", err)
					dialog.ShowError(err, a.window)
				} else {
					a.log("已删除: %s", absPath)
					if onChanged != nil {
						onChanged()
					}
				}
			}, a.window)
	})

	renameBtn := widget.NewButtonWithIcon("", theme.DocumentCreateIcon(), func() {
		nameEntry := widget.NewEntry()
		nameEntry.SetText(filepath.Base(absPath))
		dialog.ShowForm("重命名文件", "确定", "取消",
			[]*widget.FormItem{{Text: "新文件名", Widget: nameEntry}},
			func(ok bool) {
				if !ok {
					return
				}
				newName := strings.TrimSpace(nameEntry.Text)
				if newName == "" || newName == filepath.Base(absPath) {
					return
				}
				newPath, err := fileops.RenameFile(absPath, newName)
				if err != nil {
					a.log("重命名失败: %v", err)
					dialog.ShowError(err, a.window)
				} else {
					a.log("已重命名: %s -> %s", filepath.Base(absPath), filepath.Base(newPath))
					if onChanged != nil {
						onChanged()
					}
				}
			}, a.window)
	})

	btns := container.NewHBox(renameBtn, delBtn)
	return container.NewBorder(nil, nil, nil, btns, label)
}

// ================================================================
//  同步页面
// ================================================================

func (a *App) buildSyncPage() fyne.CanvasObject {
	// 文件夹选择
	a.syncFolderBox = container.NewVBox()
	a.syncFolderEntries = nil
	for _, p := range a.cfg.FolderPaths {
		a.addSyncFolderRow(p)
	}
	for len(a.syncFolderEntries) < 2 {
		a.addSyncFolderRow("")
	}

	addBtn := widget.NewButtonWithIcon("添加文件夹", theme.ContentAddIcon(), func() {
		a.addSyncFolderRow("")
	})

	// 操作按钮
	a.syncScanBtn = widget.NewButtonWithIcon("扫描对比", theme.SearchIcon(), a.onSyncScan)
	a.syncScanBtn.Importance = widget.HighImportance
	a.syncStartBtn = widget.NewButtonWithIcon("开始同步", theme.MailSendIcon(), a.onSyncStart)
	a.syncStartBtn.Importance = widget.SuccessImportance
	a.syncStartBtn.Disable()
	a.syncCancelBtn = widget.NewButtonWithIcon("取消", theme.CancelIcon(), a.onSyncCancel)
	a.syncCancelBtn.Disable()

	btnRow := container.NewHBox(a.syncScanBtn, a.syncStartBtn, layout.NewSpacer(), a.syncCancelBtn)

	// 差异列表
	a.syncDiffBox = container.NewVBox(widget.NewLabel("点击 \"扫描对比\" 查看文件差异..."))
	diffScroll := container.NewScroll(a.syncDiffBox)
	diffScroll.SetMinSize(fyne.NewSize(0, 200))

	top := container.NewVBox(
		widget.NewLabelWithStyle("同步文件夹", fyne.TextAlignLeading, fyne.TextStyle{Bold: true}),
		a.syncFolderBox,
		addBtn,
		widget.NewSeparator(),
		btnRow,
		widget.NewSeparator(),
		widget.NewLabelWithStyle("差异预览", fyne.TextAlignLeading, fyne.TextStyle{Bold: true}),
	)

	return container.NewBorder(top, nil, nil, nil, diffScroll)
}

func (a *App) addSyncFolderRow(initialPath string) {
	idx := len(a.syncFolderEntries)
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

	capturedIdx := idx
	removeBtn := widget.NewButtonWithIcon("", theme.DeleteIcon(), func() {
		if len(a.syncFolderEntries) <= 2 {
			dialog.ShowInformation("提示", "至少需要保留两个文件夹", a.window)
			return
		}
		a.removeSyncFolderRow(capturedIdx)
	})

	row := container.NewBorder(nil, nil, nil, container.NewHBox(browseBtn, removeBtn), entry)
	a.syncFolderEntries = append(a.syncFolderEntries, entry)
	a.syncFolderBox.Add(row)
}

func (a *App) removeSyncFolderRow(idx int) {
	if idx < 0 || idx >= len(a.syncFolderEntries) {
		return
	}
	paths := a.getSyncFolderPaths()
	paths = append(paths[:idx], paths[idx+1:]...)
	a.syncFolderEntries = nil
	a.syncFolderBox.RemoveAll()
	for _, p := range paths {
		a.addSyncFolderRow(p)
	}
}

func (a *App) getSyncFolderPaths() []string {
	paths := make([]string, len(a.syncFolderEntries))
	for i, e := range a.syncFolderEntries {
		paths[i] = strings.TrimSpace(e.Text)
	}
	return paths
}

func (a *App) onSyncScan() {
	if !a.setBusy(true) {
		return
	}

	a.syncScanBtn.Disable()
	a.syncStartBtn.Disable()
	a.progressBar.SetValue(0)
	a.progressLabel.SetText("正在扫描...")

	paths := a.getSyncFolderPaths()
	var validPaths []string
	for _, p := range paths {
		if p != "" {
			validPaths = append(validPaths, p)
		}
	}
	if len(validPaths) < 2 {
		dialog.ShowInformation("提示", "请至少选择两个有效的文件夹路径", a.window)
		a.syncScanBtn.Enable()
		a.setBusy(false)
		return
	}

	a.log("开始扫描 %d 个文件夹...", len(validPaths))

	go func() {
		defer func() {
			a.setBusy(false)
			a.syncScanBtn.Enable()
		}()

		extensions := a.cfg.GetExtensionsMap()
		var results []*scanner.ScanResult

		for i, p := range validPaths {
			a.progressLabel.SetText(fmt.Sprintf("正在扫描文件夹 %d/%d: %s", i+1, len(validPaths), p))
			a.progressBar.SetValue(float64(i) / float64(len(validPaths)))

			result, err := scanner.ScanDir(p, extensions)
			if err != nil {
				a.log("扫描失败: %s - %v", p, err)
				continue
			}
			a.log("扫描完成: %s - 找到 %d 个音频文件", p, len(result.Files))
			results = append(results, result)
		}

		if len(results) < 2 {
			a.progressLabel.SetText("扫描失败：有效文件夹不足")
			dialog.ShowError(fmt.Errorf("成功扫描的文件夹不足2个，无法对比"), a.window)
			return
		}

		a.progressLabel.SetText("正在对比差异...")
		diff := compare.CompareFolders(results)
		a.mu.Lock()
		a.syncDiffResult = diff
		a.mu.Unlock()

		// 更新差异预览
		a.syncDiffBox.RemoveAll()
		if diff.TotalCopyCount == 0 {
			a.syncDiffBox.Add(widget.NewLabelWithStyle("所有文件夹已完全同步，无差异！", fyne.TextAlignCenter, fyne.TextStyle{Bold: true}))
		} else {
			for i, tasks := range diff.MissingFiles {
				if len(tasks) == 0 {
					continue
				}
				a.syncDiffBox.Add(widget.NewLabelWithStyle(
					fmt.Sprintf("▶ %s 缺少 %d 个文件：", results[i].RootDir, len(tasks)),
					fyne.TextAlignLeading, fyne.TextStyle{Bold: true}))

				showCount := len(tasks)
				if showCount > 200 {
					showCount = 200
				}
				for j := 0; j < showCount; j++ {
					task := tasks[j]
					text := fmt.Sprintf("  %s  (%s)", task.RelPath, scanner.FormatSize(task.SourceFile.Size))
					a.syncDiffBox.Add(a.makeFileActionRow(task.SourceFile.AbsPath, text, nil))
				}
				if len(tasks) > 200 {
					a.syncDiffBox.Add(widget.NewLabel(fmt.Sprintf("  ... 还有 %d 个文件未显示", len(tasks)-200)))
				}
				a.syncDiffBox.Add(widget.NewSeparator())
			}
		}

		a.progressBar.SetValue(1)
		if diff.TotalCopyCount == 0 {
			a.progressLabel.SetText("扫描完成：所有文件夹已同步，无需操作")
		} else {
			a.progressLabel.SetText(fmt.Sprintf("扫描完成：需要复制 %d 个文件 (%s)",
				diff.TotalCopyCount, scanner.FormatSize(diff.TotalCopySize)))
			a.syncStartBtn.Enable()
		}
	}()
}

func (a *App) onSyncStart() {
	a.mu.Lock()
	diff := a.syncDiffResult
	a.mu.Unlock()
	if diff == nil {
		return
	}
	if !a.setBusy(true) {
		return
	}

	dialog.ShowConfirm("确认同步",
		fmt.Sprintf("即将复制 %d 个文件 (%s)，是否继续？",
			diff.TotalCopyCount, scanner.FormatSize(diff.TotalCopySize)),
		func(ok bool) {
			if !ok {
				a.setBusy(false)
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

	a.syncScanBtn.Disable()
	a.syncStartBtn.Disable()
	a.syncCancelBtn.Enable()
	a.progressBar.SetValue(0)
	a.log("开始同步...")
	syncStart := time.Now()

	go func() {
		defer func() {
			cancel()
			a.mu.Lock()
			a.cancelFn = nil
			a.mu.Unlock()
			a.setBusy(false)
			a.syncScanBtn.Enable()
			a.syncCancelBtn.Disable()
		}()

		s := syncer.New(func(p syncer.Progress) {
			if p.TotalBytes > 0 {
				a.progressBar.SetValue(float64(p.BytesCopied) / float64(p.TotalBytes))
			}
			speedStr, etaStr := "", ""
			if p.Speed > 0 {
				speedStr = syncer.FormatSpeed(p.Speed)
				etaStr = syncer.FormatDuration(p.ETA)
			}
			if speedStr != "" {
				a.progressLabel.SetText(fmt.Sprintf("[%d/%d]  %s  |  剩余 %s  |  %s",
					p.CurrentNum, p.TotalFiles, speedStr, etaStr, p.CurrentFile))
			} else {
				a.progressLabel.SetText(fmt.Sprintf("[%d/%d]  %s", p.CurrentNum, p.TotalFiles, p.CurrentFile))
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

func (a *App) onSyncCancel() {
	a.mu.Lock()
	if a.cancelFn != nil {
		a.cancelFn()
		a.log("用户取消同步操作")
	}
	a.mu.Unlock()
}

// ================================================================
//  取出页面：将子文件夹内的音乐文件全部移动到根目录
// ================================================================

func (a *App) buildExtractPage() fyne.CanvasObject {
	a.extFolderEntry = widget.NewEntry()
	a.extFolderEntry.SetPlaceHolder("选择主文件夹...")

	browseBtn := widget.NewButtonWithIcon("浏览", theme.FolderOpenIcon(), func() {
		dialog.ShowFolderOpen(func(dir fyne.ListableURI, err error) {
			if err != nil {
				dialog.ShowError(err, a.window)
				return
			}
			if dir == nil {
				return
			}
			a.extFolderEntry.SetText(dir.Path())
		}, a.window)
	})

	folderRow := container.NewBorder(nil, nil, nil, browseBtn, a.extFolderEntry)

	a.extScanBtn = widget.NewButtonWithIcon("扫描预览", theme.SearchIcon(), a.onExtScan)
	a.extScanBtn.Importance = widget.HighImportance
	a.extStartBtn = widget.NewButtonWithIcon("开始取出", theme.MailSendIcon(), a.onExtStart)
	a.extStartBtn.Importance = widget.SuccessImportance
	a.extStartBtn.Disable()

	btnRow := container.NewHBox(a.extScanBtn, a.extStartBtn)

	a.extPreviewBox = container.NewVBox(
		widget.NewLabel("选择文件夹后点击 \"扫描预览\"，查看子文件夹中的音乐文件..."),
	)
	previewScroll := container.NewScroll(a.extPreviewBox)
	previewScroll.SetMinSize(fyne.NewSize(0, 200))

	top := container.NewVBox(
		widget.NewLabelWithStyle("取出文件", fyne.TextAlignLeading, fyne.TextStyle{Bold: true}),
		widget.NewLabel("将主文件夹内所有子文件夹中的音乐文件移动到主文件夹根目录。"),
		folderRow,
		widget.NewSeparator(),
		btnRow,
		widget.NewSeparator(),
		widget.NewLabelWithStyle("取出预览", fyne.TextAlignLeading, fyne.TextStyle{Bold: true}),
	)

	return container.NewBorder(top, nil, nil, nil, previewScroll)
}

func (a *App) onExtScan() {
	folder := strings.TrimSpace(a.extFolderEntry.Text)
	if folder == "" {
		dialog.ShowInformation("提示", "请先选择一个文件夹", a.window)
		return
	}
	if !a.setBusy(true) {
		return
	}

	a.extScanBtn.Disable()
	a.extStartBtn.Disable()
	a.progressBar.SetValue(0)
	a.progressLabel.SetText("正在扫描...")
	a.log("取出扫描: %s", folder)

	go func() {
		defer func() {
			a.setBusy(false)
			a.extScanBtn.Enable()
		}()

		scanResult, err := scanner.ScanDir(folder, a.cfg.GetExtensionsMap())
		if err != nil {
			a.progressLabel.SetText("扫描失败")
			a.log("扫描失败: %v", err)
			dialog.ShowError(err, a.window)
			return
		}

		// 筛选出不在根目录的文件（即在子文件夹中的文件）
		var needMove []*scanner.FileInfo
		for _, fi := range scanResult.Files {
			// 如果 OrigPath 包含 /，说明在子文件夹中
			if strings.Contains(fi.OrigPath, "/") {
				needMove = append(needMove, fi)
			}
		}

		a.mu.Lock()
		a.extFiles = needMove
		a.extRootDir = scanResult.RootDir
		a.mu.Unlock()

		// 更新预览
		a.extPreviewBox.RemoveAll()

		if len(needMove) == 0 {
			a.extPreviewBox.Add(widget.NewLabelWithStyle(
				"所有音乐文件都已在根目录中，无需取出！",
				fyne.TextAlignCenter, fyne.TextStyle{Bold: true}))
			a.progressLabel.SetText("扫描完成：无需取出")
		} else {
			totalInRoot := len(scanResult.Files) - len(needMove)
			summary := fmt.Sprintf("共 %d 个音频文件，其中 %d 个已在根目录，%d 个在子文件夹中需要取出",
				len(scanResult.Files), totalInRoot, len(needMove))
			a.extPreviewBox.Add(widget.NewLabel(summary))
			a.extPreviewBox.Add(widget.NewSeparator())

			showCount := len(needMove)
			if showCount > 300 {
				showCount = 300
			}
			for i := 0; i < showCount; i++ {
				fi := needMove[i]
				fileName := filepath.Base(fi.AbsPath)
				text := fmt.Sprintf("  %s  →  %s  (%s)", fi.OrigPath, fileName, scanner.FormatSize(fi.Size))
				a.extPreviewBox.Add(a.makeFileActionRow(fi.AbsPath, text, nil))
			}
			if len(needMove) > 300 {
				a.extPreviewBox.Add(widget.NewLabel(fmt.Sprintf("  ... 还有 %d 个文件未显示", len(needMove)-300)))
			}

			a.progressLabel.SetText(fmt.Sprintf("扫描完成：%d 个文件需要取出", len(needMove)))
			a.extStartBtn.Enable()
		}

		a.progressBar.SetValue(1)
		a.log("取出扫描完成：%d 个文件在子文件夹中", len(needMove))
	}()
}

func (a *App) onExtStart() {
	a.mu.Lock()
	files := a.extFiles
	rootDir := a.extRootDir
	a.mu.Unlock()
	if len(files) == 0 {
		return
	}
	if !a.setBusy(true) {
		return
	}

	dialog.ShowConfirm("确认取出",
		fmt.Sprintf("即将把 %d 个文件从子文件夹移动到根目录。\n同名文件会自动加序号，移动后会清理空文件夹。\n是否继续？", len(files)),
		func(ok bool) {
			if !ok {
				a.setBusy(false)
				return
			}
			a.doExtract(files, rootDir)
		}, a.window)
}

func (a *App) doExtract(files []*scanner.FileInfo, rootDir string) {
	a.extScanBtn.Disable()
	a.extStartBtn.Disable()
	a.progressBar.SetValue(0)
	a.log("开始取出 %d 个文件...", len(files))
	start := time.Now()

	go func() {
		defer func() {
			a.setBusy(false)
			a.extScanBtn.Enable()
		}()

		total := len(files)
		moved := 0
		var errors []string

		for i, fi := range files {
			a.progressBar.SetValue(float64(i+1) / float64(total))
			fileName := filepath.Base(fi.AbsPath)
			a.progressLabel.SetText(fmt.Sprintf("[%d/%d] %s", i+1, total, fileName))

			dstPath := filepath.Join(rootDir, fileName)
			dstPath = fileops.UniqueDestPath(dstPath)

			if err := fileops.MoveFile(fi.AbsPath, dstPath); err != nil {
				errors = append(errors, fmt.Sprintf("%s: %v", fileName, err))
				a.log("移动失败: %s - %v", fileName, err)
			} else {
				moved++
			}
		}

		// 清理空文件夹
		cleaned, _ := fileops.CleanEmptyDirs(rootDir)
		if cleaned > 0 {
			a.log("清理了 %d 个空文件夹", cleaned)
		}

		elapsed := time.Since(start)
		if len(errors) > 0 {
			a.progressLabel.SetText(fmt.Sprintf("取出完成，但有 %d 个错误", len(errors)))
			a.log("取出完成：成功 %d，失败 %d，耗时 %s", moved, len(errors), syncer.FormatDuration(elapsed))
		} else {
			a.progressBar.SetValue(1)
			a.progressLabel.SetText(fmt.Sprintf("取出完成！移动 %d 个文件，耗时 %s", moved, syncer.FormatDuration(elapsed)))
			a.log("取出完成！移动 %d 个文件，清理 %d 个空文件夹，耗时 %s", moved, cleaned, syncer.FormatDuration(elapsed))
			dialog.ShowInformation("完成",
				fmt.Sprintf("取出完成！\n移动了 %d 个文件到根目录\n清理了 %d 个空文件夹\n耗时 %s",
					moved, cleaned, syncer.FormatDuration(elapsed)), a.window)
		}
	}()
}

// ================================================================
//  查重页面
// ================================================================

func (a *App) buildDuplicatePage() fyne.CanvasObject {
	a.dupFolderEntry = widget.NewEntry()
	a.dupFolderEntry.SetPlaceHolder("选择要查重的音乐文件夹...")

	browseBtn := widget.NewButtonWithIcon("浏览", theme.FolderOpenIcon(), func() {
		dialog.ShowFolderOpen(func(dir fyne.ListableURI, err error) {
			if err != nil {
				dialog.ShowError(err, a.window)
				return
			}
			if dir == nil {
				return
			}
			a.dupFolderEntry.SetText(dir.Path())
		}, a.window)
	})

	folderRow := container.NewBorder(nil, nil, nil, browseBtn, a.dupFolderEntry)

	a.dupModeSelect = widget.NewRadioGroup(
		[]string{"精确模式（文件名完全一致）", "智能模式（去序号/括号/歌手名，比较核心歌名）"},
		nil)
	a.dupModeSelect.SetSelected("精确模式（文件名完全一致）")

	a.dupScanBtn = widget.NewButtonWithIcon("查找重复", theme.SearchIcon(), a.onDupScan)
	a.dupScanBtn.Importance = widget.HighImportance

	a.dupResultBox = container.NewVBox(
		widget.NewLabel("选择文件夹和模式后点击 \"查找重复\"..."),
	)
	resultScroll := container.NewScroll(a.dupResultBox)
	resultScroll.SetMinSize(fyne.NewSize(0, 200))

	top := container.NewVBox(
		widget.NewLabelWithStyle("查找重复文件", fyne.TextAlignLeading, fyne.TextStyle{Bold: true}),
		widget.NewLabel("扫描文件夹中的音频文件，按文件名查找重复。"),
		folderRow,
		widget.NewSeparator(),
		widget.NewLabel("查重模式："),
		a.dupModeSelect,
		widget.NewSeparator(),
		a.dupScanBtn,
		widget.NewSeparator(),
		widget.NewLabelWithStyle("查重结果", fyne.TextAlignLeading, fyne.TextStyle{Bold: true}),
	)

	return container.NewBorder(top, nil, nil, nil, resultScroll)
}

func (a *App) onDupScan() {
	folder := strings.TrimSpace(a.dupFolderEntry.Text)
	if folder == "" {
		dialog.ShowInformation("提示", "请先选择一个文件夹", a.window)
		return
	}
	if !a.setBusy(true) {
		return
	}

	a.dupScanBtn.Disable()
	a.progressBar.SetValue(0)
	a.progressLabel.SetText("正在扫描查重...")
	a.log("开始查重: %s", folder)

	// 确定模式
	mode := duplicate.ModeExact
	if strings.HasPrefix(a.dupModeSelect.Selected, "智能") {
		mode = duplicate.ModeSmart
	}

	go func() {
		defer func() {
			a.setBusy(false)
			a.dupScanBtn.Enable()
		}()

		// 扫描
		a.progressLabel.SetText("正在扫描文件...")
		scanResult, err := scanner.ScanDir(folder, a.cfg.GetExtensionsMap())
		if err != nil {
			a.progressLabel.SetText("扫描失败")
			a.log("查重扫描失败: %v", err)
			dialog.ShowError(err, a.window)
			return
		}
		a.log("扫描完成: 找到 %d 个音频文件", len(scanResult.Files))

		// 查重
		a.progressLabel.SetText("正在比对文件名...")
		a.progressBar.SetValue(0.5)
		result := duplicate.FindDuplicates(scanResult, mode)

		a.mu.Lock()
		a.dupResult = result
		a.mu.Unlock()

		// 显示结果（闭包捕获 folder 和 mode，用于重新扫描）
		a.showDupResults(result, folder, mode)

		a.progressBar.SetValue(1)
		if result.TotalDups == 0 {
			a.progressLabel.SetText("查重完成：未找到重复文件")
			a.log("查重完成：%d 个文件，无重复", result.TotalFiles)
		} else {
			a.progressLabel.SetText(fmt.Sprintf("查重完成：找到 %d 组重复（%d 个冗余文件）",
				len(result.Groups), result.TotalDups))
			a.log("查重完成：%d 个文件，%d 组重复，%d 个冗余文件",
				result.TotalFiles, len(result.Groups), result.TotalDups)
		}
	}()
}

func (a *App) showDupResults(result *duplicate.DuplicateResult, folder string, mode duplicate.Mode) {
	a.dupResultBox.RemoveAll()

	if result.TotalDups == 0 {
		a.dupResultBox.Add(widget.NewLabelWithStyle(
			fmt.Sprintf("扫描 %d 个文件，未找到重复！", result.TotalFiles),
			fyne.TextAlignCenter, fyne.TextStyle{Bold: true}))
		return
	}

	summary := fmt.Sprintf("扫描 %d 个文件，找到 %d 组重复（%d 个冗余文件）",
		result.TotalFiles, len(result.Groups), result.TotalDups)
	a.dupResultBox.Add(widget.NewLabel(summary))
	a.dupResultBox.Add(widget.NewSeparator())

	showGroups := len(result.Groups)
	if showGroups > 100 {
		showGroups = 100
	}

	for i := 0; i < showGroups; i++ {
		group := result.Groups[i]
		header := fmt.Sprintf("▶ 重复组 [%s]（%d 个文件）：", group.MatchKey, len(group.Files))
		a.dupResultBox.Add(widget.NewLabelWithStyle(header, fyne.TextAlignLeading, fyne.TextStyle{Bold: true}))

		for _, fe := range group.Files {
			text := fmt.Sprintf("  %s  (%s)  %s",
				fe.RelPath, scanner.FormatSize(fe.Size), fe.ModTime.Format("2006-01-02 15:04"))
			absPath := fe.AbsPath
			a.dupResultBox.Add(a.makeFileActionRow(absPath, text, func() {
				// 删除/重命名后重新查重刷新列表
				a.log("文件已变更，建议重新查重")
			}))
		}
		a.dupResultBox.Add(widget.NewSeparator())
	}

	if len(result.Groups) > 100 {
		a.dupResultBox.Add(widget.NewLabel(fmt.Sprintf("... 还有 %d 组未显示", len(result.Groups)-100)))
	}
}
