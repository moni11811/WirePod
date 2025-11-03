package main

import (
	"archive/zip"
	"bytes"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/app"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"
	"github.com/kercre123/wire-pod/chipper/pkg/initwirepod"
	"github.com/kercre123/wire-pod/chipper/pkg/logger"
	"github.com/kercre123/wire-pod/chipper/pkg/mdnshandler"
	"github.com/kercre123/wire-pod/chipper/pkg/vars"
	wirepod_vosk "github.com/kercre123/wire-pod/chipper/pkg/wirepod/stt/vosk"
	"github.com/wlynxg/anet"
)

const (
	remoteWirepodEnvVar  = "WIREPOD_REMOTE_BASE"
	remoteWirepodPrefKey = "remote_wirepod_base"
)

var (
	DataPath          string
	remoteWirepodBase string
	robotDetails      []string
)

func IsConnedToWifi() bool {
	ifaces, _ := anet.Interfaces()
	for _, iface := range ifaces {
		if iface.Name == "wlan0" {
			return true
		}
	}
	return false
}

func main() {
	myApp := app.New()
	myApp.Settings().SetTheme(theme.DarkTheme())
	DataPath = filepath.Dir(myApp.Storage().RootURI().Path())
	logger.Println("DATAPATH: " + DataPath)
	version := myApp.Metadata().Version
	if NeedUnzip(version) {
		fmt.Println("Unzipping static content")
		DeleteStaticContent()
		DoUnzip()
	}
	vars.AndroidPath = DataPath
	vars.Packaged = true
	PodWindow(myApp)
	myApp.Run()
}

func PodWindow(myApp fyne.App) {

	window := myApp.NewWindow("pod")
	window.SetMaster()

	var stuffContainer fyne.CanvasObject

	prefs := myApp.Preferences()

	remoteStatusLabel := widget.NewLabel("")
	remoteStatusLabel.Wrapping = fyne.TextWrapWord
	robotDetailsLabel := widget.NewLabel("")
	robotDetailsLabel.Wrapping = fyne.TextWrapWord

	remoteBaseEntry := widget.NewEntry()
	remoteBaseEntry.SetPlaceHolder("http://wirepod.local:8080")
	remoteWirepodBase = getInitialRemoteBase(prefs)
	remoteBaseEntry.SetText(remoteWirepodBase)

	loadRobots := widget.NewButton("Load robot activations", func() {
		base := strings.TrimSpace(remoteBaseEntry.Text)
		remoteWirepodBase = base
		prefs.SetString(remoteWirepodPrefKey, base)
		if err := loadRobotOptions(base, remoteStatusLabel, robotDetailsLabel); err != nil {
			dialog.ShowError(err, window)
		}
	})

	firstCard := widget.NewCard("WirePod", "", container.NewVBox(
		widget.NewLabel("Remote WirePod base URL or IP"),
		remoteBaseEntry,
		loadRobots,
		remoteStatusLabel,
		robotDetailsLabel,
	))

	exitButton := widget.NewButton("Exit", func() {
		os.Exit(0)
	})

	contextCheck := widget.NewCheck("with specific grammer?", func(checked bool) {
		if checked {
			wirepod_vosk.GrammerEnable = true
		} else {
			wirepod_vosk.GrammerEnable = false
		}
	})

	var linkLabel *widget.RichText
	linkLabel = widget.NewRichTextWithText("Configuration/setup page:")
	linkLabel.Hide()

	var hyprLink *widget.Hyperlink
	hyprLink = widget.NewHyperlink("test", &url.URL{
		Scheme: "http",
		Host:   "",
	})
	hyprLink.Hide()

	secondCard := widget.NewCard("WirePod Control", "", container.NewWithoutLayout())
	var startButton *widget.Button
	startButton = widget.NewButton("Start", func() {
		if !IsConnedToWifi() {
			dialog.ShowCustom("This device must be connected to Wi-Fi first", "OK", container.NewWithoutLayout(), window)
			return
		}
		base := strings.TrimSpace(remoteBaseEntry.Text)
		remoteWirepodBase = base
		prefs.SetString(remoteWirepodPrefKey, base)
		if err := loadRobotOptions(base, remoteStatusLabel, robotDetailsLabel); err != nil {
			secondCard.SetSubTitle("Failed to load robot activations")
			dialog.ShowError(err, window)
			return
		}
		secondCard.SetSubTitle("Running!")
		go func() {
			http.DefaultTransport.(*http.Transport).TLSClientConfig = &tls.Config{InsecureSkipVerify: true}
			go mdnshandler.PostmDNS()
			go func() {
				PingJdocsInit()
				PingJdocsStart()
			}()
			hyprLink.SetText("http://" + vars.GetOutboundIP().String() + ":8080")
			hyprLink.SetURL(&url.URL{
				Scheme: "http",
				Host:   vars.GetOutboundIP().String() + ":8080",
			})
			hyprLink.Show()
			linkLabel.Show()
			startButton.Disable()
			contextCheck.Disable()
			initwirepod.StartFromProgramInit(wirepod_vosk.Init, wirepod_vosk.STT, wirepod_vosk.Name)
			startButton.Enable()
			contextCheck.Enable()
			hyprLink.Hide()
			linkLabel.Hide()
			secondCard.SetSubTitle("wirepod failed :(")
		}()
	})

	stuffContainer = container.NewVScroll(container.NewVBox(
		firstCard,
		exitButton,
		widget.NewSeparator(),
		secondCard,
		linkLabel,
		hyprLink,
		contextCheck,
		startButton,
	))

	window.SetContent(stuffContainer)

	loadRobotOptions(remoteWirepodBase, remoteStatusLabel, robotDetailsLabel)

	window.Show()
}

func getInitialRemoteBase(prefs fyne.Preferences) string {
	if env := strings.TrimSpace(os.Getenv(remoteWirepodEnvVar)); env != "" {
		return env
	}
	if prefs == nil {
		return ""
	}
	return prefs.StringWithFallback(remoteWirepodPrefKey, "")
}

func loadRobotOptions(base string, statusLabel, detailsLabel *widget.Label) error {
	trimmed := strings.TrimSpace(base)
	remoteWirepodBase = trimmed
	fallbackMsg := ""

	if trimmed != "" {
		infoURL, err := buildRemoteInfoURL(trimmed)
		if err != nil {
			fallbackMsg = fmt.Sprintf("Remote WirePod base \"%s\" is invalid: %v.", trimmed, err)
			logger.Println(fallbackMsg)
		} else {
			client := &http.Client{Timeout: 5 * time.Second}
			resp, err := client.Get(infoURL.String())
			if err != nil {
				fallbackMsg = fmt.Sprintf("Unable to reach remote WirePod at %s: %v.", infoURL.Host, err)
				logger.Println(fallbackMsg)
			} else {
				defer resp.Body.Close()
				if resp.StatusCode >= 200 && resp.StatusCode < 300 {
					body, err := io.ReadAll(resp.Body)
					if err != nil {
						fallbackMsg = fmt.Sprintf("Failed to read remote WirePod response: %v.", err)
						logger.Println(fallbackMsg)
					} else {
						var info vars.RobotInfoStore
						if err := json.Unmarshal(body, &info); err != nil {
							fallbackMsg = fmt.Sprintf("Failed to decode remote WirePod response: %v.", err)
							logger.Println(fallbackMsg)
						} else {
							vars.BotInfo = info
							cacheRobotInfo(body)
							updateRobotDetails(info, detailsLabel)
							statusLabel.SetText(fmt.Sprintf("Loaded %d robot(s) from remote WirePod at %s.", len(info.Robots), infoURL.Host))
							return nil
						}
					}
				} else {
					fallbackMsg = fmt.Sprintf("Remote WirePod at %s returned status %s.", infoURL.Host, resp.Status)
					logger.Println(fallbackMsg)
				}
			}
		}
	} else {
		fallbackMsg = "Remote WirePod base URL not set."
	}

	info, err := loadRobotOptionsFromFile()
	if err != nil {
		updateRobotDetails(vars.RobotInfoStore{}, detailsLabel)
		if fallbackMsg != "" {
			statusLabel.SetText(fmt.Sprintf("%s Unable to load local robot info: %v", fallbackMsg, err))
		} else {
			statusLabel.SetText(fmt.Sprintf("Unable to load local robot info: %v", err))
		}
		return err
	}

	vars.BotInfo = info
	updateRobotDetails(info, detailsLabel)
	if fallbackMsg != "" {
		statusLabel.SetText(fmt.Sprintf("%s Loaded %d robot(s) from local cache.", fallbackMsg, len(info.Robots)))
	} else {
		statusLabel.SetText(fmt.Sprintf("Loaded %d robot(s) from local cache.", len(info.Robots)))
	}
	return nil
}

func buildRemoteInfoURL(base string) (*url.URL, error) {
	formatted := strings.TrimSpace(base)
	if !strings.Contains(formatted, "://") {
		formatted = "http://" + formatted
	}
	parsed, err := url.Parse(formatted)
	if err != nil {
		return nil, err
	}
	return parsed.ResolveReference(&url.URL{Path: "/api-sdk/get_sdk_info"}), nil
}

func loadRobotOptionsFromFile() (vars.RobotInfoStore, error) {
	var lastErr error
	for _, path := range botInfoCandidatePaths() {
		if path == "" {
			continue
		}
		data, err := os.ReadFile(path)
		if err != nil {
			lastErr = err
			continue
		}
		var info vars.RobotInfoStore
		if err := json.Unmarshal(data, &info); err != nil {
			lastErr = err
			continue
		}
		return info, nil
	}
	if lastErr == nil {
		lastErr = fmt.Errorf("no bot info paths available")
	}
	return vars.RobotInfoStore{}, lastErr
}

func botInfoCandidatePaths() []string {
	var paths []string
	if vars.AndroidPath != "" {
		paths = append(paths, filepath.Join(vars.AndroidPath, vars.PodName, "jdocs", vars.BotInfoName))
	}
	if vars.BotInfoPath != "" {
		paths = append(paths, vars.BotInfoPath)
	}
	seen := make(map[string]struct{})
	var unique []string
	for _, p := range paths {
		if p == "" {
			continue
		}
		if _, ok := seen[p]; ok {
			continue
		}
		seen[p] = struct{}{}
		unique = append(unique, p)
	}
	return unique
}

func cacheRobotInfo(data []byte) {
	for _, path := range botInfoCandidatePaths() {
		if path == "" {
			continue
		}
		if err := os.MkdirAll(filepath.Dir(path), 0777); err != nil {
			logger.Println("Failed to create directory for robot info cache: " + err.Error())
			continue
		}
		if err := os.WriteFile(path, data, 0644); err != nil {
			logger.Println("Failed to write robot info cache: " + err.Error())
			continue
		}
		return
	}
}

func updateRobotDetails(info vars.RobotInfoStore, detailsLabel *widget.Label) {
	robotDetails = make([]string, 0, len(info.Robots))
	for _, robot := range info.Robots {
		detail := fmt.Sprintf("%s (%s)", robot.Esn, robot.IPAddress)
		if robot.GUID != "" {
			detail += " GUID:" + robot.GUID
		}
		if robot.Activated {
			detail += " [activated]"
		}
		robotDetails = append(robotDetails, detail)
	}
	if len(robotDetails) == 0 {
		detailsLabel.SetText("No robots available.")
		return
	}
	detailsLabel.SetText(strings.Join(robotDetails, "\n"))
}

func DeleteStaticContent() {
	os.RemoveAll(filepath.Join(DataPath, "/static"))
}

func NeedUnzip(version string) bool {
	versionFilePath := filepath.Join(DataPath, "/static/version")
	versionFileBytes, err := os.ReadFile(versionFilePath)
	if err != nil {
		return true
	}
	fmt.Println(version, string(versionFileBytes))
	if strings.TrimSpace(version) == strings.TrimSpace(string(versionFileBytes)) {
		return false
	}
	return true
}

func DoUnzip() {
	UnzipBytes(resourceStaticZip.Content(), filepath.Join(DataPath, "/static/"))
}

func UnzipBytes(zipBytes []byte, destDir string) error {
	reader, err := zip.NewReader(bytes.NewReader(zipBytes), int64(len(zipBytes)))
	if err != nil {
		return err
	}

	for _, file := range reader.File {
		logger.Println(file.Name)
		path := filepath.Join(destDir, file.Name)
		if file.FileInfo().IsDir() {
			os.MkdirAll(path, os.ModePerm)
			continue
		}
		if err := os.MkdirAll(filepath.Dir(path), os.ModePerm); err != nil {
			return err
		}

		outFile, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, file.Mode())
		if err != nil {
			return err
		}

		rc, err := file.Open()
		if err != nil {
			outFile.Close()
			return err
		}

		_, err = io.Copy(outFile, rc)
		outFile.Close()
		rc.Close()

		if err != nil {
			return err
		}
	}

	return nil
}
