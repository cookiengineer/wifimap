package location

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"strings"
	"time"

	"wifimap/model"
)

type gpsdProvider struct {
	address string
	conn    net.Conn
	reader  *bufio.Reader
	started time.Time
}

type gpsdMessage struct {
	Class      string   `json:"class"`
	Mode       int      `json:"mode"`
	Time       string   `json:"time"`
	Lat        *float64 `json:"lat"`
	Lon        *float64 `json:"lon"`
	Alt        *float64 `json:"alt"`
	EPH        *float64 `json:"eph"`
	EPV        *float64 `json:"epv"`
	Speed      *float64 `json:"speed"`
	Track      *float64 `json:"track"`
	Satellites []struct {
		Used bool `json:"used"`
	} `json:"satellites"`
}

func newGPSD(address string) (*gpsdProvider, error) {
	address = strings.TrimSpace(address)
	address = strings.TrimPrefix(address, "gpsd://")
	address = strings.TrimPrefix(address, "tcp://")
	if address == "" {
		address = "127.0.0.1:2947"
	}
	if !strings.Contains(address, ":") {
		address += ":2947"
	}
	return &gpsdProvider{address: address, started: time.Now()}, nil
}

func (g *gpsdProvider) Name() string { return "gpsd" }

func (g *gpsdProvider) Close() error {
	if g.conn != nil {
		err := g.conn.Close()
		g.conn = nil
		return err
	}
	return nil
}

func (g *gpsdProvider) ensure(ctx context.Context) error {
	if g.conn != nil {
		return nil
	}
	dialer := net.Dialer{Timeout: 3 * time.Second}
	conn, err := dialer.DialContext(ctx, "tcp", g.address)
	if err != nil {
		return fmt.Errorf("gpsd connect %s: %w", g.address, err)
	}
	if _, err := conn.Write([]byte("?WATCH={\"enable\":true,\"json\":true}\n")); err != nil {
		_ = conn.Close()
		return fmt.Errorf("gpsd watch: %w", err)
	}
	g.conn = conn
	g.reader = bufio.NewReader(conn)
	g.started = time.Now()
	return nil
}

func (g *gpsdProvider) Current(ctx context.Context) (model.GPSFix, error) {
	if err := g.ensure(ctx); err != nil {
		return model.GPSFix{}, err
	}
	if deadline, ok := ctx.Deadline(); ok {
		_ = g.conn.SetReadDeadline(deadline)
	} else {
		_ = g.conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	}

	sats := 0
	for {
		line, err := g.reader.ReadString('\n')
		if err != nil {
			_ = g.Close()
			if ctx.Err() != nil {
				return model.GPSFix{}, ctx.Err()
			}
			return model.GPSFix{}, fmt.Errorf("gpsd read: %w", err)
		}
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var msg gpsdMessage
		if err := json.Unmarshal([]byte(line), &msg); err != nil {
			continue
		}
		if msg.Class == "SKY" && len(msg.Satellites) > 0 {
			sats = 0
			for _, sat := range msg.Satellites {
				if sat.Used {
					sats++
				}
			}
			if sats == 0 {
				sats = len(msg.Satellites)
			}
			continue
		}
		if msg.Class != "TPV" || msg.Mode < 2 || msg.Lat == nil || msg.Lon == nil {
			continue
		}

		now := time.Now().UTC()
		fixTime := now
		validTime := false
		if msg.Time != "" {
			if parsed, err := time.Parse(time.RFC3339Nano, msg.Time); err == nil {
				fixTime = parsed.UTC()
				validTime = true
			}
		}
		fix := model.GPSFix{
			V:         model.Version,
			TS:        fixTime.Format(time.RFC3339Nano),
			MonoMS:    time.Since(g.started).Milliseconds(),
			Lat:       *msg.Lat,
			Lon:       *msg.Lon,
			AltM:      msg.Alt,
			EPHM:      msg.EPH,
			EPVM:      msg.EPV,
			Mode:      msg.Mode,
			Sats:      sats,
			SpeedMPS:  msg.Speed,
			TrackDeg:  msg.Track,
			Source:    "gpsd",
			ValidTime: validTime,
		}
		return fix, nil
	}
}
