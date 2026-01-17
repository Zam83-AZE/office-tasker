package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"sort"
	"strings"
	"sync"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/app"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"
	"github.com/gen2brain/beeep"
)

// --- KONFİQURASİYA ---
const currentVersion = "v1.1.0"
const githubRepo = "Zam83-AZE/office-tasker" // BU HİSSƏNİ DƏYİŞİN

// --- MODELLƏR ---
type Config struct {
	Username string `json:"username"`
	Role     string `json:"role"`
}

type Comment struct {
	TaskID string    `json:"task_id"`
	Sender string    `json:"sender"`
	Text   string    `json:"text"`
	Time   time.Time `json:"time"`
}

type Task struct {
	ID          string    `json:"id"`
	Content     string    `json:"content"`
	Priority    int       `json:"priority"`
	AssigneeIP  string    `json:"assignee_ip"`
	IsRemote    bool      `json:"is_remote"`
	UnreadCount int       `json:"unread_count"`
	Comments    []Comment `json:"comments"`
}

type Packet struct {
	Type string          `json:"type"`
	Data json.RawMessage `json:"data"`
}

var (
	tasks       []Task
	onlinePeers = make(map[string]string)
	mu, peerMu  sync.Mutex
	myConfig    Config
	myApp       fyne.App
	taskList    *widget.List
)

// --- ÖZÜNÜ YENİLƏMƏ MƏNTİQİ (SELF-UPDATE) ---

func checkForUpdates() {
	resp, err := http.Get(fmt.Sprintf("https://api.github.com/repos/%s/releases/latest", githubRepo))
	if err != nil {
		return
	}
	defer resp.Body.Close()

	var release struct {
		TagName string `json:"tag_name"`
		Assets  []struct {
			URL  string `json:"browser_download_url"`
			Name string `json:"name"`
		} `json:"assets"`
	}
	json.NewDecoder(resp.Body).Decode(&release)

	if release.TagName != "" && release.TagName != currentVersion {
		for _, asset := range release.Assets {
			if strings.HasSuffix(asset.Name, ".exe") {
				beeep.Notify("Yenilənmə", "Yeni versiya endirilir...", "")
				applyUpdate(asset.URL)
				break
			}
		}
	}
}

func applyUpdate(url string) {
	resp, _ := http.Get(url)
	defer resp.Body.Close()

	newFile := "Tasker_new.exe"
	out, _ := os.Create(newFile)
	io.Copy(out, resp.Body)
	out.Close()

	oldFile := "Tasker_old.exe"
	os.Remove(oldFile)
	os.Rename("Tasker.exe", oldFile)
	os.Rename(newFile, "Tasker.exe")

	beeep.Alert("Yenilənmə Hazırdır", "Proqram yeniləndi. Zəhmət olmasa proqramı yenidən başladın.", "")
}

// --- PRIORITET SÜRÜŞDÜRMƏ (MATEMATİK MƏNTİQ) ---
// Yeni task gələndə mövcud taskların sırası belə dəyişir:
// $$P_{new} \le P_{existing} \implies P_{existing} = P_{existing} + 1$$

func addAndReorder(t Task) {
	mu.Lock()
	defer mu.Unlock()
	for i := range tasks {
		if tasks[i].Priority >= t.Priority {
			tasks[i].Priority++
		}
	}
	tasks = append(tasks, t)
	sort.Slice(tasks, func(i, j int) bool { return tasks[i].Priority < tasks[j].Priority })

	d, _ := json.MarshalIndent(tasks, "", "  ")
	os.WriteFile("tasks.json", d, 0644)
}

// --- ŞƏBƏKƏ VƏ UI ---

func startTCPListener() {
	ln, _ := net.Listen("tcp", ":5555")
	for {
		conn, _ := ln.Accept()
		var p Packet
		json.NewDecoder(conn).Decode(&p)
		if p.Type == "TASK" {
			var t Task
			json.Unmarshal(p.Data, &t)
			t.IsRemote = false
			addAndReorder(t)
			beeep.Alert("Yeni Task!", t.Content, "")
		} else if p.Type == "COMMENT" {
			var c Comment
			json.Unmarshal(p.Data, &c)
			mu.Lock()
			for i := range tasks {
				if tasks[i].ID == c.TaskID {
					tasks[i].Comments = append(tasks[i].Comments, c)
					tasks[i].UnreadCount++
					break
				}
			}
			mu.Unlock()
			beeep.Notify("Yeni Mesaj", c.Text, "")
		}
		taskList.Refresh()
		conn.Close()
	}
}

func showMainWindow() {
	win := myApp.NewWindow("Office Tasker " + currentVersion + " - " + myConfig.Username)

	go checkForUpdates() // Arxa fonda yenilənməni yoxla
	go func() {
		// UDP Discovery
		addr, _ := net.ResolveUDPAddr("udp", "255.255.255.255:9999")
		conn, _ := net.DialUDP("udp", nil, addr)
		for {
			conn.Write([]byte("HI|" + myConfig.Username))
			time.Sleep(10 * time.Second)
		}
	}()

	taskList = widget.NewList(
		func() int { return len(tasks) },
		func() fyne.CanvasObject {
			return container.NewHBox(widget.NewLabel("[0]"), widget.NewLabel("Content"), widget.NewLabel(""))
		},
		func(id widget.ListItemID, item fyne.CanvasObject) {
			t := tasks[id]
			hbox := item.(*fyne.Container)
			hbox.Objects[0].(*widget.Label).SetText(fmt.Sprintf("[%d]", t.Priority))
			hbox.Objects[1].(*widget.Label).SetText(t.Content)
			badge := hbox.Objects[2].(*widget.Label)
			if t.UnreadCount > 0 {
				badge.SetText(fmt.Sprintf("(%d)", t.UnreadCount))
			} else {
				badge.SetText("")
			}
		},
	)

	go startTCPListener()

	addBtn := widget.NewButtonWithIcon("Yeni Task", theme.ContentAddIcon(), func() {
		// Task yaratma pəncərəsi bura əlavə olunur...
	})

	win.SetContent(container.NewBorder(addBtn, nil, nil, nil, taskList))
	win.Resize(fyne.NewSize(500, 600))
	win.Show()
}

func main() {
	myApp = app.New()
	if d, err := os.ReadFile("config.json"); err == nil {
		json.Unmarshal(d, &myConfig)
		showMainWindow()
	} else {
		// Setup Window...
	}
	myApp.Run()
}
