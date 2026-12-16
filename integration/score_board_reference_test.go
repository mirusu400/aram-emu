//go:build windows || darwin || linux

package integration

import (
	"context"
	"crypto/sha256"
	"fmt"
	"image"
	"image/draw"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"

	"github.com/mirusu400/aram-core/application"
	"github.com/mirusu400/aram-frontend/frontend"
)

// Original SKT GNEX/GVM titles open their ranking pages in the handset
// browser. Each case plays to the game's own confirmation screen, accepts it
// and opens the page the virtual network service returns for that URL.
func TestReferenceHandsetScoreBoards(t *testing.T) {
	tests := []struct {
		variable string
		// seed is a page an earlier handset opened.
		seed string
		// keys reach the confirmation screen identified by region and hash.
		keys   string
		region image.Rectangle
		hash   string
		// confirm makes the guest open target. A target ending in "=" is a
		// prefix: the field it ends with is the score the game decided.
		confirm, target string
		// label and lines describe the first page section. %[1]s is this
		// handset, %[2]s the seeding handset and %[3]s the submitted score.
		label, lines string
	}{
		{
			// 무한도전 모드 ends on its own; the 랭킹등록 board follows the tally.
			variable: "ARAM_REFERENCE_KANG_RANKING",
			keys:     "250 ok 60 ok 60 num2",
			region:   image.Rect(32, 38, 68, 54),
			hash:     "de643d16ba5eb5d7fa57cb4429fe349cc12dccf23724f4e6f52e3f423644bae4",
			confirm:  "ok 60 num1 60",
			target:   "http://wap2.entaz.com:86/skt/gvm_kang/r.asp?g=10002&s=",
			label:    "무한도전 모드",
			lines:    "1위  %[1]s  %[3]s표 (나)",
		},
		{
			// 랭킹보기 on the main menu asks before sending the starting funds.
			variable: "ARAM_REFERENCE_ZZAYO_RANKING",
			keys:     "300 ok 60 num2 60",
			region:   image.Rect(8, 36, 120, 118),
			hash:     "06a394fe3b42b97feee8b1c08f5085c851c495d851e8df5fe1b665619410115c",
			confirm:  "num1 60",
			target:   "http://wap.mjoynet.com:9090/r.jsp?id=zzayo&p=300",
			label:    "보유 자금",
			lines:    "1위  %[1]s  300만원 (나)",
		},
		{
			variable: "ARAM_REFERENCE_NOM_RANKING",
			seed:     "http://mobile.gamevil.com/r/n/r1.asp?g=10240&a=40&v=102",
			keys:     "300 ok 60 down down down down ok 60",
			region:   image.Rect(24, 36, 88, 128),
			hash:     "f3ca802e35cb5328494031694915d4792471ab22a2794ae8272cc644c861b27e",
			confirm:  "ok 60",
			target:   "http://mobile.gamevil.com/r/n/r1.asp?g=10240&a=0&v=102",
			label:    "점수",
			lines:    "1위  %[2]s  40점\n2위  %[1]s  0점 (나)",
		},
		{
			// 점수보기 shows 재산, 현금 and 인기도; # registers them. A
			// handset that has not started a business sends zeros.
			variable: "ARAM_REFERENCE_FRUIT_RANKING",
			seed:     "http://sonew.co.kr/ranking/fruit/insert.php?pm=500&pm1=0&pm2=0&up=0&up1=0&gu=5&en=0",
			keys:     "300 ok 60 ok 90 down 20 down 20 down 20 ok 60",
			region:   image.Rect(12, 26, 112, 104),
			hash:     "eba5b594641d9d688d868e40e973f9a393ed9c93075a37af834004fc60cd2f98",
			confirm:  "hash 60 ok 60",
			target:   "http://sonew.co.kr/ranking/fruit/insert.php?pm=0&pm1=0&pm2=0&up=0&up1=0&gu=0&en=0",
			label:    "현금",
			lines:    "1위  %[2]s  50000원\n2위  %[1]s  0원 (나)",
		},
		{
			// 랭킹등록 shows the hero's level and 영웅대회 record.
			variable: "ARAM_REFERENCE_SWORD_RANKING",
			keys:     "200 ok 60 up 20 up 20 up 20 up 20 up 20 up 20 up 20 up 40 ok 60",
			region:   image.Rect(0, 14, 128, 80),
			hash:     "5e071daf7731c692e1d7d9a483b2bdd5b8e6dc3b4860c538c86544de12b9eed6",
			confirm:  "ok 60",
			target:   "http://www.mgamer.co.kr/sword/rank_list.asp?x=1&y=0",
			label:    "레벨",
			lines:    "1위  %[1]s  1 (나)",
		},
		{
			// 기타메뉴 > 랭킹확인 only views the board.
			variable: "ARAM_REFERENCE_OP1_RANKING",
			seed:     "http://ppda.net/011/op1/end.php?charac=1&amp;jumsu=12",
			keys:     "300 ok 60 ok 60 ok 200 up 20 ok 60 down 20 ok 120",
			region:   image.Rect(12, 44, 116, 104),
			hash:     "6aeb525c21b89ec4b8e4da3e34d099c82dad71d1dfb431ca664d6f6de480b6b8",
			confirm:  "ok 60",
			target:   "http://ppda.net/011/op1/rank.php",
			label:    "아케이드",
			lines:    "1위  %[2]s  1200점",
		},
		{
			variable: "ARAM_REFERENCE_OP2_RANKING",
			seed:     "http://ppda.net/011/op2/end.php?charac=0&amp;jumsu=7&amp;rr=1",
			keys:     "300 ok 60 ok 60 ok 200 up 30 up 30 ok 120",
			region:   image.Rect(12, 44, 116, 104),
			hash:     "6aeb525c21b89ec4b8e4da3e34d099c82dad71d1dfb431ca664d6f6de480b6b8",
			confirm:  "ok 60",
			target:   "http://ppda.net/011/op2/rank.php",
			label:    "아케이드",
			lines:    "1위  %[2]s  700점",
		},
	}
	for _, tc := range tests {
		t.Run(tc.variable, func(t *testing.T) {
			path := os.Getenv(tc.variable)
			if path == "" {
				t.Skip(tc.variable + " is not set to the original package")
			}
			isolateHandsets(t)
			catalog := httptest.NewServer(http.NotFoundHandler())
			t.Cleanup(catalog.Close)
			h := NewNativeHandset()
			t.Cleanup(func() { h.Close(); h.CloseNetwork() })
			h.cheatStore.baseURL = catalog.URL
			if err := h.ConfigureStateRoot(t.TempDir()); err != nil {
				t.Fatal(err)
			}
			peer := NewNativeHandset()
			t.Cleanup(func() { peer.CloseNetwork() })
			if tc.seed != "" {
				if status, body := peer.factory.(application.Factory).RankingExchange("GET", tc.seed, nil); status != 200 {
					t.Fatalf("seed %d %s", status, body)
				}
			}
			ctx := context.Background()
			if _, err := h.Open(ctx, frontend.OpenRequest{Path: path}); err != nil {
				t.Fatal(err)
			}
			if err := h.Execute(ctx, frontend.CommandStart); err != nil {
				t.Fatal(err)
			}
			playHandsetKeys(t, h, tc.keys)
			// Game timers can move the screen by a few seconds; wait for it.
			digest := ""
			for waited := 0; ; waited += 30 {
				if digest = screenDigest(t, h, tc.region); digest == tc.hash {
					break
				}
				if waited >= 6000 {
					t.Fatalf("screen %v digest %s, want %s", tc.region, digest, tc.hash)
				}
				playHandsetKeys(t, h, "30")
			}
			if requests := h.ExternalRequests(); len(requests) != 0 {
				t.Fatalf("early guest requests: %+v", requests)
			}
			playHandsetKeys(t, h, tc.confirm)
			requests := h.ExternalRequests()
			if len(requests) != 1 || requests[0].Kind != frontend.ExternalRequestRanking {
				t.Fatalf("guest requests: %+v", requests)
			}
			score := ""
			if target := requests[0].Target; strings.HasSuffix(tc.target, "=") {
				name := tc.target[strings.LastIndex(tc.target, "&")+1 : len(tc.target)-1]
				guest, err := url.Parse(target)
				if err == nil {
					score = guest.Query().Get(name)
				}
				if !strings.HasPrefix(target, tc.target) || score == "" || strings.Trim(score, "0123456789") != "" {
					t.Fatalf("guest target %q", target)
				}
			} else if target != tc.target {
				t.Fatalf("guest target %q, want %q", target, tc.target)
			}
			page, err := h.OpenGameRanking(requests[0].Sequence)
			want := fmt.Sprintf(tc.lines, h.VirtualHandsetNumber(), peer.VirtualHandsetNumber(), score)
			if err != nil || len(page.Sections) == 0 || page.Sections[0].Label != tc.label ||
				strings.Join(page.Sections[0].Lines, "\n") != want {
				t.Fatalf("handset page %+v, %v; want %s %q", page, err, tc.label, want)
			}
			if len(h.ExternalRequests()) != 0 {
				t.Fatal("original guest request still pending")
			}
			t.Logf("guest %s -> %s: %s", requests[0].Target, page.Title, page.Sections[0].Lines[0])
		})
	}
}

func screenDigest(t *testing.T, h *NativeHandset, region image.Rectangle) string {
	t.Helper()
	frame := h.VideoFrame().Image
	if frame == nil || !region.In(frame.Bounds()) {
		t.Fatalf("missing screen region %v", region)
	}
	pixels := image.NewRGBA(image.Rect(0, 0, region.Dx(), region.Dy()))
	draw.Draw(pixels, pixels.Bounds(), frame, region.Min, draw.Src)
	return fmt.Sprintf("%x", sha256.Sum256(pixels.Pix))
}
