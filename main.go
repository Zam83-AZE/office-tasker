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
	"fyne.io/fyne/v2/layout"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"
	"github.com/gen2brain/beeep"
	"github.com/google/uuid"
)

// --- KONFİQURASİYA ---
const currentVersion = "v1.1.3"
const githubRepo = "Zam83-AZE/office-tasker" // REPO ADINIZI BURA YAZIN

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
	Creator     string    `json:"creator"`
	Assignee    string    `json:"assignee"`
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
	mainWin     fyne.Window
	taskList    *widget.List
)

// --- BİZNES MƏNTİQİ (PRIORITY SHIFT) ---
// Əgər yeni taskın prioriteti mövcud taskdan kiçik və ya bərabərdirsə,
// mövcud taskların sırası belə dəyişir:
// $$P_{new} \le P_{existing} \implies P_{existing} = P_{existing} + 1$$
func addAndReorder(t Task) {
	mu.Lock()
	for i := range tasks {
		if tasks[i].Priority >= t.Priority {
			tasks[i].Priority++
		}
	}
	tasks = append(tasks, t)
	sort.Slice(tasks, func(i, j int) bool {
		return tasks[i].Priority < tasks[j].Priority
	})
	mu.Unlock()
	saveTasks()
}

// --- DATA LAYER ---
func saveConfig() {
	d, _ := json.Marshal(myConfig)
	_ = os.WriteFile("config.json", d, 0644)
}

func loadTasks() {
	mu.Lock()
	defer mu.Unlock()
	d, err := os.ReadFile("tasks.json")
	if err == nil {
		_ = json.Unmarshal(d, &tasks)
	}
}

func saveTasks() {
	mu.Lock()
	defer mu.Unlock()
	d, _ := json.MarshalIndent(tasks, "", "  ")
	_ = os.WriteFile("tasks.json", d, 0644)
}

// --- UPDATE LOGIC ---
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
	_ = json.NewDecoder(resp.Body).Decode(&release)

	if release.TagName != "" && release.TagName != currentVersion {
		for _, asset := range release.Assets {
			if strings.HasSuffix(asset.Name, ".exe") {
				applyUpdate(asset.URL)
				break
			}
		}
	}
}

func applyUpdate(url string) {
	resp, _ := http.Get(url)
	defer resp.Body.Close()
	out, _ := os.Create("Tasker_new.exe")
	_, _ = io.Copy(out, resp.Body)
	out.Close()
	_ = os.Rename("Tasker.exe", "Tasker_old.exe")
	_ = os.Rename("Tasker_new.exe", "Tasker.exe")
	beeep.Alert("Yeniləndi", "Proqram yeniləndi. Zəhmət olmasa yenidən başladın.", "")
}

// --- NETWORK ---
func startTCPListener() {
	ln, err := net.Listen("tcp", ":5555")
	if err != nil {
		return
	}
	for {
		conn, _ := ln.Accept()
		var p Packet
		_ = json.NewDecoder(conn).Decode(&p)
		if p.Type == "TASK" {
			var t Task
			_ = json.Unmarshal(p.Data, &t)
			t.IsRemote = false
			addAndReorder(t)
			beeep.Alert("Yeni Task!", t.Content, "")
		} else if p.Type == "COMMENT" {
			var c Comment
			_ = json.Unmarshal(p.Data, &c)
			mu.Lock()
			for i := range tasks {
				if tasks[i].ID == c.TaskID {
					tasks[i].Comments = append(tasks[i].Comments, c)
					tasks[i].UnreadCount++
					break
				}
			}
			mu.Unlock()
			saveTasks()
			beeep.Notify("Yeni Mesaj: "+c.Sender, c.Text, "")
		}
		if taskList != nil {
			taskList.Refresh()
		}
		conn.Close()
	}
}

func broadcastPresence() {
	addr, _ := net.ResolveUDPAddr("udp", "255.255.255.255:9999")
	conn, _ := net.DialUDP("udp", nil, addr)
	for {
		_, _ = conn.Write([]byte("HI|" + myConfig.Username))
		time.Sleep(10 * time.Second)
	}
}

func listenForPeers() {
	pc, _ := net.ListenPacket("udp", ":9999")
	buf := make([]byte, 1024)
	for {
		n, addr, _ := pc.ReadFrom(buf)
		msg := string(buf[:n])
		if strings.HasPrefix(msg, "HI|") {
			name := msg[3:]
			ip := strings.Split(addr.String(), ":")[0]
			if name != myConfig.Username {
				peerMu.Lock()
				onlinePeers[name] = ip
				peerMu.Unlock()
			}
		}
	}
}

// --- UI WINDOWS ---
func showSetupWindow() {
	win := myApp.NewWindow("Quraşdırma")
	nameEntry := widget.NewEntry()
	nameEntry.SetText(myConfig.Username)
	roleSelect := widget.NewSelect([]string{"Müdir", "İşçi"}, nil)
	roleSelect.SetSelected(myConfig.Role)

	win.SetContent(container.NewVBox(
		widget.NewLabel("Adınız:"), nameEntry,
		widget.NewLabel("Rolunuz:"), roleSelect,
		widget.NewButton("Yadda Saxla", func() {
			if nameEntry.Text != "" {
				myConfig.Username = nameEntry.Text
				myConfig.Role = roleSelect.Selected
				saveConfig()
				win.Close()
				showMainWindow()
			}
		}),
	))
	win.CenterOnScreen()
	win.Show()
}

func showMainWindow() {
	mainWin = myApp.NewWindow("Office Tasker " + currentVersion + " - " + myConfig.Username)
	loadTasks()

	taskList = widget.NewList(
		func() int { return len(tasks) },
		func() fyne.CanvasObject {
			return container.NewHBox(
				widget.NewLabel("[0]"),
				widget.NewLabel("Content"),
				layout.NewSpacer(),
				widget.NewButtonWithIcon("", theme.MailReplyIcon(), func() {}),
				widget.NewLabel(""),
			)
		},
		func(id widget.ListItemID, item fyne.CanvasObject) {
			t := tasks[id]
			hbox := item.(*fyne.Container)
			hbox.Objects[0].(*widget.Label).SetText(fmt.Sprintf("[%d]", t.Priority))
			hbox.Objects[1].(*widget.Label).SetText(t.Content)

			btn := hbox.Objects[3].(*widget.Button)
			btn.OnTapped = func() { showChatWindow(t.ID) }

			badge := hbox.Objects[4].(*widget.Label)
			if t.UnreadCount > 0 {
				badge.SetText(fmt.Sprintf("(%d)", t.UnreadCount))
			} else {
				badge.SetText("")
			}

			if t.IsRemote {
				hbox.Objects[1].(*widget.Label).TextStyle = fyne.TextStyle{Italic: true}
			}
		},
	)

	addBtn := widget.NewButtonWithIcon("Yeni Task", theme.ContentAddIcon(), func() { showAddTaskWindow() })
	setBtn := widget.NewButtonWithIcon("", theme.SettingsIcon(), func() { mainWin.Close(); showSetupWindow() })

	topBar := container.NewHBox(widget.NewLabel(myConfig.Role), layout.NewSpacer(), addBtn, setBtn)
	mainWin.SetContent(container.NewBorder(topBar, nil, nil, nil, taskList))

	go startTCPListener()
	go broadcastPresence()
	go listenForPeers()
	go checkForUpdates()

	mainWin.Resize(fyne.NewSize(500, 600))
	mainWin.Show()
}

func showAddTaskWindow() {
	win := myApp.NewWindow("Yeni Tapşırıq")
	content := widget.NewEntry()
	prio := widget.NewEntry()
	prio.SetText("1")

	var names []string
	names = append(names, "Özümə")
	peerMu.Lock()
	for n := range onlinePeers {
		names = append(names, n)
	}
	peerMu.Unlock()
	assign := widget.NewSelect(names, nil)
	assign.SetSelected("Özümə")

	win.SetContent(container.NewVBox(
		widget.NewLabel("Nə edilməlidir?"), content,
		widget.NewLabel("Prioritet (Sıra):"), prio,
		widget.NewLabel("Kimə:"), assign,
		widget.NewButton("Yarat və Göndər", func() {
			var p int
			fmt.Sscanf(prio.Text, "%d", &p)
			ip := "127.0.0.1"
			isRem := false
			if assign.Selected != "Özümə" {
				peerMu.Lock()
				ip = onlinePeers[assign.Selected]
				peerMu.Unlock()
				isRem = true
			}
			t := Task{
				ID: uuid.New().String(), Content: content.Text, Priority: p,
				Assignee: assign.Selected, AssigneeIP: ip, IsRemote: isRem,
				Creator: myConfig.Username,
			}
			if isRem {
				d, _ := json.Marshal(t)
				go func() {
					c, err := net.DialTimeout("tcp", ip+":5555", 3*time.Second)
					if err == nil {
						_ = json.NewEncoder(c).Encode(Packet{Type: "TASK", Data: d})
						c.Close()
					}
				}()
			}
			addAndReorder(t)
			taskList.Refresh()
			win.Close()
		}),
	))
	win.Resize(fyne.NewSize(300, 300))
	win.Show()
}

func showChatWindow(tID string) {
	var target *Task
	mu.Lock()
	for i := range tasks {
		if tasks[i].ID == tID {
			target = &tasks[i]
			target.UnreadCount = 0
			break
		}
	}
	mu.Unlock()
	if target == nil {
		return
	}

	win := myApp.NewWindow("Müzakirə: " + target.Content)
	commList := widget.NewList(
		func() int { return len(target.Comments) },
		func() fyne.CanvasObject { return widget.NewLabel("") },
		func(id widget.ListItemID, item fyne.CanvasObject) {
			c := target.Comments[id]
			item.(*widget.Label).SetText(fmt.Sprintf("[%s]: %s", c.Sender, c.Text))
		},
	)

	input := widget.NewEntry()
	send := widget.NewButton("Göndər", func() {
		if input.Text == "" {
			return
		}
		comm := Comment{TaskID: tID, Sender: myConfig.Username, Text: input.Text, Time: time.Now()}
		mu.Lock()
		target.Comments = append(target.Comments, comm)
		mu.Unlock()
		saveTasks()

		cData, _ := json.Marshal(comm)
		go func() {
			c, err := net.DialTimeout("tcp", target.AssigneeIP+":5555", 3*time.Second)
			if err == nil {
				_ = json.NewEncoder(c).Encode(Packet{Type: "COMMENT", Data: cData})
				c.Close()
			}
		}()
		input.SetText("")
		commList.Refresh()
		taskList.Refresh()
	})

	win.SetContent(container.NewBorder(nil, container.NewVBox(input, send), nil, nil, commList))
	win.Resize(fyne.NewSize(400, 400))
	win.Show()
}

func main() {
	myApp = app.New()
	myApp.Settings().SetTheme(theme.DarkTheme())

	confData, err := os.ReadFile("config.json")
	if err == nil {
		_ = json.Unmarshal(confData, &myConfig)
		showMainWindow()
	} else {
		showSetupWindow()
	}
	myApp.Run()
}
