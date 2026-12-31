package env

import (
	"context"
	"fmt"
	"math/rand/v2"
	"net"
	"strconv"
)

// Ports come from below the ranges Linux (32768+) and Windows (49152+) hand out
// to outgoing connections, so a bot's own sockets cannot take a reserved port.
const (
	firstPort = 20000
	lastPort  = 31999
)

// pickPorts chooses ports that nothing listens on and no known environment has
// reserved. A stopped or starting environment keeps its reservation, which a
// bind test alone would miss.
func pickPorts(reserved map[int]bool, viewer bool) (Ports, error) {
	want := 3
	if viewer {
		want = 4
	}
	var picked []int
	for range 2000 {
		port := firstPort + rand.IntN(lastPort-firstPort+1)
		if reserved[port] || !portFree(port) {
			continue
		}
		reserved[port] = true
		if picked = append(picked, port); len(picked) < want {
			continue
		}
		ports := Ports{Server: picked[0], ServerV6: picked[1], Control: picked[2]}
		if viewer {
			ports.Viewer = picked[3]
		}
		return ports, nil
	}
	return Ports{}, fmt.Errorf("no free ports between %d and %d", firstPort, lastPort)
}

// portFree reports whether port can be bound for TCP and UDP. BDS uses TCP for
// signaling and UDP for play. A machine without IPv6 is not a taken port.
func portFree(port int) bool {
	hosts := map[string]string{"0.0.0.0": "4", "127.0.0.1": "4"}
	if canBind("6", "::", 0) {
		hosts["::"] = "6"
	}
	for host, family := range hosts {
		if !canBind(family, host, port) {
			return false
		}
	}
	return true
}

func canBind(family, host string, port int) bool {
	address := net.JoinHostPort(host, strconv.Itoa(port))
	// The way Go listens by itself also gets a port that BDS cannot have.
	like := net.ListenConfig{Control: bindLikeBDS}
	tcp, err := like.Listen(context.Background(), "tcp"+family, address)
	if err != nil {
		return false
	}
	_ = tcp.Close()
	udp, err := net.ListenPacket("udp"+family, address)
	if err != nil {
		return false
	}
	_ = udp.Close()
	return true
}
