package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/mirusu400/aram-core/core"
	"github.com/mirusu400/aram-core/skvm"
	"github.com/mirusu400/aram-emu/internal/productconfig"
	"github.com/mirusu400/aram-networkd/server"
)

// With the original archive, verify the product factory, HTTP bridge, disk
// database, and original Java ranking parser in one exchange.
func TestSharedServerWithWelusiaGuests(t *testing.T) {
	path := os.Getenv("ARAM_TEST_WELUSIA")
	if path == "" {
		t.Skip("set ARAM_TEST_WELUSIA to the authorized Welusia archive")
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	const digest = "d1b55085bddc0829201fbad43bd6072f5b0fb9b7dd805eca147422867f1a35b2"
	if fmt.Sprintf("%x", sha256.Sum256(b)) != digest {
		t.Fatal("unsupported fixture hash")
	}
	handler, err := server.New(filepath.Join(t.TempDir(), "scores.json"), "09900000001")
	if err != nil {
		t.Fatal(err)
	}
	httpd := httptest.NewServer(handler)
	defer httpd.Close()
	// A separately hosted replacement can expose the game's original paths.
	legacy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.URL.Path = "/v1/wrs.welus.com" + r.URL.Path
		handler.ServeHTTP(w, r)
	}))
	defer legacy.Close()
	t.Setenv("ARAM_NETWORK_SERVER", httpd.URL)
	t.Setenv("ARAM_RANKING_SERVER", "")
	t.Setenv("ARAM_HTTP_ROUTES", "")
	ctx := context.Background()
	for i, number := range []string{"09900000001", "09900000002", ""} {
		if number == "" {
			t.Setenv("ARAM_HTTP_ROUTES", "http://wrs.welus.com="+legacy.URL)
			t.Setenv("ARAM_RANKING_SERVER", "http://127.0.0.1:0")
		}
		t.Setenv("ARAM_NETWORK_NUMBER", number)
		factory := productconfig.ApplicationFactory()
		m, err := factory.Create(ctx, core.Source{Name: "welusia.zip", SHA256: digest, ReaderAt: bytes.NewReader(b), Size: int64(len(b))})
		if err != nil {
			t.Fatal(err)
		}
		defer m.Close()
		vm := m.(interface{ VM() *skvm.VM }).VM()
		receiver := vm.NewObject("bm", nil)
		if _, _, err := vm.InvokeVirtual(ctx, receiver, "<init>", "()V"); err != nil {
			t.Fatal(err)
		}
		game, order := skvm.ReferenceValue(vm.NewString("welusia")), skvm.ReferenceValue(vm.NewString("a"))
		submitted, _, err := vm.InvokeVirtual(ctx, receiver, "a", "(Ljava/lang/String;JLjava/lang/String;)Z", game, skvm.LongValue(2500+int64(i)), order)
		if err != nil || submitted != skvm.IntValue(1) {
			t.Fatalf("submit = %v, %v", submitted, err)
		}
		result, _, err := vm.InvokeVirtual(ctx, receiver, "a", "(Ljava/lang/String;Ljava/lang/String;I)Z", game, order, skvm.IntValue(5))
		if err != nil || result != skvm.IntValue(1) {
			t.Fatalf("view = %v, %v", result, err)
		}
		obj, _ := vm.Object(receiver)
		ref, err := obj.Fields["bm\x00a\x00[[Ljava/lang/String;"].Reference()
		if err != nil {
			t.Fatal(err)
		}
		table, ok := vm.Object(ref)
		if !ok || table.Array == nil || len(table.Array.Elements) != i+1 {
			t.Fatal("guest did not parse the shared board")
		}
		for j, value := range table.Array.Elements {
			ref, err := value.Reference()
			if err != nil {
				t.Fatal(err)
			}
			row, ok := vm.Object(ref)
			if !ok || row.Array == nil || len(row.Array.Elements) != 3 {
				t.Fatal("invalid guest ranking row")
			}
			ref, err = row.Array.Elements[1].Reference()
			if err != nil {
				t.Fatal(err)
			}
			player, err := vm.String(ref)
			if err != nil || player == "" || (j < 2 && player != fmt.Sprintf("0990000000%d", j+1)) {
				t.Fatalf("row %d player = %q, %v", j+1, player, err)
			}
		}
	}
}
