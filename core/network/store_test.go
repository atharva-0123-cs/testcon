package network

import (
	"os"
	"testing"
)

func TestNetworkStore(t *testing.T) {
	t.Setenv("PIKA_STORAGE_ROOT", t.TempDir())
	if ValidName("bridge") || ValidName("host") || ValidName("none") || ValidName("../bad") {
		t.Fatal("reserved or invalid name accepted")
	}
	if _, err := Create("testnet", []string{"not-an-ip"}); err == nil {
		t.Fatal("invalid DNS accepted")
	}
	def, err := Create("testnet", []string{"1.1.1.1"})
	if err != nil {
		t.Fatal(err)
	}
	if def.Name != "testnet" || len(def.DNS) != 1 {
		t.Fatalf("definition = %+v", def)
	}
	got, err := Get("testnet")
	if err != nil || got.Name != "testnet" {
		t.Fatalf("Get = %+v, %v", got, err)
	}
	if _, err := os.Stat(NetworksDir() + "/testnet.json"); err != nil {
		t.Fatal(err)
	}
	list, err := List()
	if err != nil || len(list) != 2 || list[0].Name != "bridge" {
		t.Fatalf("List = %+v, %v", list, err)
	}
	if err := Remove("testnet"); err != nil {
		t.Fatal(err)
	}
	if _, err := Get("testnet"); err == nil {
		t.Fatal("removed network still exists")
	}
	if err := Remove("bridge"); err == nil {
		t.Fatal("removed built-in bridge")
	}
}
