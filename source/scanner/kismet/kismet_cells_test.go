package kismet

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestScanAllCells(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `[
			{
				"kismet.device.base.key": "wifi-1",
				"kismet.device.base.macaddr": "AA:BB:CC:DD:EE:01",
				"kismet.device.base.name": "AP",
				"kismet.device.base.type": "Wi-Fi AP",
				"kismet.device.base.phyname": "IEEE802.11",
				"kismet.device.base.channel": 1,
				"kismet.device.base.frequency": 2412,
				"kismet.device.base.last_time": 100,
				"kismet.device.base.signal": {"kismet.common.signal.last_signal": -50}
			},
			{
				"kismet.device.base.key": "26201_12345_67890",
				"kismet.device.base.macaddr": "26201_12345_67890",
				"kismet.device.base.name": "Cell Carrier",
				"kismet.device.base.type": "Cell",
				"kismet.device.base.phyname": "LTE",
				"kismet.device.base.last_time": 100,
				"kismet.device.base.signal": {"kismet.common.signal.last_signal": -95},
				"kismet.device.base.cell": {
					"mcc": "262",
					"mnc": "01",
					"tac": 12345,
					"cid": 67890,
					"pci": 42,
					"arfcn": 6300
				}
			}
		]`)
	}))
	defer server.Close()

	backend := New(Options{Address: server.URL, Timeout: 0})
	result, err := backend.ScanAll(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(result.APs) != 1 {
		t.Fatalf("got %d APs, want 1", len(result.APs))
	}
	if len(result.Cells) != 1 {
		t.Fatalf("got %d cells, want 1", len(result.Cells))
	}
	cell := result.Cells[0]
	if cell.Type != "LTE" || cell.CellKey != "26201_12345_67890" {
		t.Fatalf("unexpected cell: %+v", cell)
	}
	if cell.MCC != "262" || cell.MNC != "01" || cell.TAC != 12345 || cell.CID != 67890 {
		t.Fatalf("unexpected cell identity: %+v", cell)
	}
	if cell.ARFCN != 6300 || cell.SignalDBM == nil || *cell.SignalDBM != -95 {
		t.Fatalf("unexpected cell signal: %+v", cell)
	}
}
