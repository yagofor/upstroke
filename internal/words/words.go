// Package words holds the few sentences that Windows itself shows for the app
// (setup, uninstall, start-up problems). The page has its own word lists.
package words

import "github.com/yagofor/upstroke/internal/brand"

// Set is one language.
type Set struct {
	SetupFailed, NeedWebView, UninstallAsk, UninstallData, UninstallDone, StartFailed, NewerWindows,
	MIDILeft, StudioLeft, NotAsAdmin string
	Done, Waiting string // notifications
}

var sets = map[string]Set{
	"en": {
		SetupFailed:   brand.Name + " could not be installed.",
		NeedWebView:   "Microsoft Edge WebView2 could not be installed. Check your internet and open the setup file again.",
		UninstallAsk:  "Remove " + brand.Name + " from this computer?",
		UninstallData: "Delete your chats and settings too?",
		UninstallDone: brand.Name + " was removed.",
		StartFailed:   brand.Name + " could not start.",
		NewerWindows:  brand.Name + " needs 64-bit Windows 10 or later.",
		MIDILeft:      "The small MIDI input for FL Studio is still there. Windows needs your permission to remove it.\n\nTry again?",
		StudioLeft:    "Our scripts may still be in FL Studio’s folder. They do nothing without the app. To delete them, open Documents, Image-Line, FL Studio, Settings, and remove the Upstroke folders under Hardware and Piano roll scripts.",
		NotAsAdmin:    "Please open " + brand.Name + " the normal way, not as administrator.",
		Done:          "It’s done.",
		Waiting:       "It’s waiting for your answer.",
	},
	"tr": {
		SetupFailed:   brand.Name + " kurulamadı.",
		NeedWebView:   "Microsoft Edge WebView2 kurulamadı. İnternetini denetle, kurulum dosyasını yeniden aç.",
		UninstallAsk:  brand.Name + " bu bilgisayardan kaldırılsın mı?",
		UninstallData: "Sohbetlerin ve ayarların da silinsin mi?",
		UninstallDone: brand.Name + " kaldırıldı.",
		StartFailed:   brand.Name + " başlatılamadı.",
		NewerWindows:  brand.Name + " için 64 bit Windows 10 ya da daha yenisi gerekiyor.",
		MIDILeft:      "FL Studio için eklediğimiz küçük MIDI girişi hâlâ duruyor. Silmek için Windows’un iznine ihtiyacımız var.\n\nYeniden deneyelim mi?",
		StudioLeft:    "Betiklerimiz FL Studio’nun klasöründe kalmış olabilir. Uygulama olmadan bir şey yapmazlar. Silmek için Belgeler, Image-Line, FL Studio, Settings klasörünü aç; Hardware ve Piano roll scripts içindeki Upstroke klasörlerini kaldır.",
		NotAsAdmin:    brand.Name + " yönetici olarak değil, normal şekilde açılmalı.",
		Done:          "İş bitti.",
		Waiting:       "Seni bekliyor.",
	},
}

// For returns the set for a language code such as "tr-TR".
func For(lang string) Set {
	if len(lang) >= 2 {
		if s, ok := sets[lang[:2]]; ok {
			return s
		}
	}
	return sets["en"]
}
