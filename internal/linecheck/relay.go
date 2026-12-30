package linecheck

import (
	"bufio"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"time"

	"github.com/google/uuid"
	"github.com/gorilla/websocket"
	"github.com/webhuage-debug/cf-workers-workbench/internal/nodeprofile"
)

const relayTestHost = "www.google.com"
const relayTestURL = "https://" + relayTestHost + "/generate_204"

type relayResult struct {
	route      RegionalRoute
	stage      string
	httpStatus int
}

type PinnedResult struct {
	Stage      string `json:"stage"`
	HTTPStatus int    `json:"http_status"`
	Colo       string `json:"colo"`
	DurationMS int64  `json:"duration_ms"`
}

// VerifyPinnedNode tests the exact public IP used by an exported node.
func VerifyPinnedNode(ctx context.Context, node nodeprofile.WSNode) PinnedResult {
	ip, err := netip.ParseAddr(node.Server)
	if err != nil || !isPublic(ip.Unmap()) {
		return PinnedResult{Stage: "address"}
	}
	return pinnedResult(ctx, ip.Unmap(), node, true)
}

func pinnedResult(ctx context.Context, ip netip.Addr, node nodeprofile.WSNode, requireColo bool) PinnedResult {
	started := time.Now()
	result := probeNodeRelay(ctx, ip, node, requireColo)
	status := result.httpStatus
	if result.stage == "" {
		status = http.StatusNoContent
	}
	return PinnedResult{result.stage, status, result.route.Colo, time.Since(started).Milliseconds()}
}

func probeRegionalRelay(parent context.Context, host string, ip netip.Addr, protocol string, key uuid.UUID) relayResult {
	route := RegionalRoute{Protocol: protocol}
	return probeNodeRelay(parent, ip, nodeprofile.WSNode{
		Protocol: protocol, Port: 443, Credential: key.String(), SNI: host, Host: host, Path: route.Path(),
	}, true)
}

func probeNodeRelay(parent context.Context, ip netip.Addr, node nodeprofile.WSNode, requireColo bool) relayResult {
	route := RegionalRoute{IP: ip.String(), Protocol: node.Protocol}
	if parent.Err() != nil {
		return relayResult{stage: "budget"}
	}
	ctx, cancel := context.WithTimeout(parent, 6*time.Second)
	defer cancel()
	deadline, _ := ctx.Deadline()
	started := time.Now()
	outer, response, stage, err := dialPinnedWebSocket(ctx, ip, node, node.Path, time.Until(deadline))
	if response != nil && response.Body != nil {
		defer response.Body.Close()
	}
	if err != nil {
		failure := relayResult{stage: stage}
		if response != nil {
			failure.httpStatus = response.StatusCode
		}
		return failure
	}
	defer outer.Close()
	colo := rayColo.FindStringSubmatch(response.Header.Get("CF-Ray"))
	if len(colo) != 2 && requireColo {
		return relayResult{stage: "colo"}
	}
	transport := &binaryStream{Conn: outer}
	outer.SetReadLimit(256 << 10)
	if err := transport.SetDeadline(deadline); err != nil {
		return relayResult{stage: "relay"}
	}
	if !verifyNodeRelay(ctx, transport, node.Protocol, node.Credential, &tls.Config{ServerName: relayTestHost, MinVersion: tls.VersionTLS12}) {
		return relayResult{stage: "relay"}
	}
	if len(colo) == 2 {
		route.Colo = colo[1]
	}
	route.Latency = time.Since(started).Milliseconds()
	return relayResult{route: route}
}

func dialPinnedWebSocket(ctx context.Context, ip netip.Addr, node nodeprofile.WSNode, path string, timeout time.Duration) (*websocket.Conn, *http.Response, string, error) {
	stage := "tcp"
	dialer := websocket.Dialer{
		HandshakeTimeout: timeout,
		NetDialTLSContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
			conn, failedAt, err := dialPinnedTLS(ctx, network, ip, node.Port, node.SNI)
			stage = failedAt
			if err == nil {
				stage = "websocket"
			}
			return conn, err
		},
	}
	target := url.URL{Scheme: "wss", Host: net.JoinHostPort(node.Host, strconv.Itoa(node.Port)), Path: path}
	connection, response, err := dialer.DialContext(ctx, target.String(), http.Header{"Host": {node.Host}})
	return connection, response, stage, err
}

func dialPinnedTLS(ctx context.Context, network string, ip netip.Addr, port int, host string) (net.Conn, string, error) {
	var direct net.Dialer
	raw, err := direct.DialContext(ctx, network, net.JoinHostPort(ip.String(), strconv.Itoa(port)))
	if err != nil {
		return nil, "tcp", err
	}
	conn := tls.Client(raw, &tls.Config{ServerName: host, MinVersion: tls.VersionTLS12})
	if err := conn.HandshakeContext(ctx); err != nil {
		_ = raw.Close()
		return nil, "tls", err
	}
	return conn, "", nil
}

func verifyNodeRelay(ctx context.Context, transport net.Conn, protocol, credential string, tlsConfig *tls.Config) bool {
	inner, err := openRelayTLS(ctx, transport, protocol, relayHeader(protocol, credential), tlsConfig)
	if err != nil {
		return false
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, relayTestURL, nil)
	if err != nil {
		return false
	}
	request.Close = true
	if err := request.Write(inner); err != nil {
		return false
	}
	response, err := http.ReadResponse(bufio.NewReader(inner), request)
	if err != nil {
		return false
	}
	if response.StatusCode != http.StatusNoContent {
		return false
	}
	return response.Body.Close() == nil
}

func relayHeader(protocol, credential string) []byte {
	return relayHeaderTo(protocol, credential, relayTestHost, 443)
}

func relayHeaderTo(protocol, credential, destination string, port uint16) []byte {
	var address []byte
	var vlessType, trojanType byte
	if ip, err := netip.ParseAddr(destination); err == nil {
		ip = ip.Unmap()
		address = ip.AsSlice()
		vlessType, trojanType = 1, 1
		if ip.Is6() {
			vlessType, trojanType = 3, 4
		}
	} else {
		if len(destination) == 0 || len(destination) > 253 {
			return nil
		}
		address = append([]byte{byte(len(destination))}, destination...)
		vlessType, trojanType = 2, 3
	}
	switch protocol {
	case "vless":
		key, err := uuid.Parse(credential)
		if err != nil {
			return nil
		}
		header := append([]byte{0}, key[:]...)
		header = binary.BigEndian.AppendUint16(append(header, 0, 1), port)
		return append(append(header, vlessType), address...)
	case "trojan":
		digest := sha256.Sum224([]byte(credential))
		header := hex.AppendEncode(nil, digest[:])
		header = append(append(header, '\r', '\n', 1, trojanType), address...)
		return append(binary.BigEndian.AppendUint16(header, port), '\r', '\n')
	default:
		return nil
	}
}

func openRelayTLS(ctx context.Context, transport net.Conn, protocol string, header []byte, config *tls.Config) (*tls.Conn, error) {
	if len(header) == 0 {
		return nil, errors.New("invalid relay header")
	}
	if _, err := transport.Write(header); err != nil {
		return nil, err
	}
	if protocol == "vless" {
		var ack [2]byte
		if _, err := io.ReadFull(transport, ack[:]); err != nil {
			return nil, err
		}
		if ack != [2]byte{} {
			return nil, errors.New("invalid VLESS response")
		}
	}
	inner := tls.Client(transport, config)
	if err := inner.HandshakeContext(ctx); err != nil {
		return nil, err
	}
	return inner, nil
}

type binaryStream struct {
	*websocket.Conn
	frame io.Reader
}

func (stream *binaryStream) Read(p []byte) (int, error) {
	for {
		if stream.frame == nil {
			kind, reader, err := stream.NextReader()
			if err != nil {
				return 0, err
			}
			if kind != websocket.BinaryMessage {
				return 0, errors.New("unexpected WebSocket message type")
			}
			stream.frame = reader
		}
		n, err := stream.frame.Read(p)
		if err != io.EOF {
			return n, err
		}
		stream.frame = nil
		if n > 0 {
			return n, nil
		}
	}
}

func (stream *binaryStream) Write(p []byte) (int, error) {
	if err := stream.WriteMessage(websocket.BinaryMessage, p); err != nil {
		return 0, err
	}
	return len(p), nil
}

func (stream *binaryStream) SetDeadline(deadline time.Time) error {
	if err := stream.SetReadDeadline(deadline); err != nil {
		return err
	}
	return stream.SetWriteDeadline(deadline)
}
