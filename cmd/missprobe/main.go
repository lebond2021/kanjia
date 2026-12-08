// Command missprobe checks the Xiaomi MISS (CS2) path against a real camera
// before any of it is wired into the runtime.
//
// It logs into the Xiaomi cloud with the same account the server uses, asks
// which P2P vendor the camera wants, builds the xiaomi:// URL the vendored
// client expects, and then reads a handful of packets.
//
//	go run ./cmd/missprobe -user 13800000000 -pass secret -list
//	go run ./cmd/missprobe -user ... -pass ... -did 1234567 -packets 40 -sd
package main

import (
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"kanjia/internal/xiaomi/proto"
	"kanjia/internal/xiaomi/proto/crypto"
	"kanjia/internal/xiaomi/proto/miss"
)

const appID = "xiaomiio"

func baseURL(region string) string {
	switch region {
	case "de", "i2", "in", "ru", "sg", "tw", "us":
		return "https://" + region + ".api.io.mi.com/app"
	}
	return "https://api.io.mi.com/app"
}

type device struct {
	Did     string `json:"did"`
	Model   string `json:"model"`
	Name    string `json:"name"`
	LocalIP string `json:"localip"`
	Online  bool   `json:"isOnline"`
}

type vendorReply struct {
	Vendor struct {
		ID     byte `json:"vendor"`
		Params struct {
			UID        string `json:"p2p_id"`
			InitString string `json:"init_string"`
			CRCKey     string `json:"crc_key"`
		} `json:"vendor_params"`
	} `json:"vendor"`
	PublicKey string `json:"public_key"`
	Sign      string `json:"sign"`
	Code      int    `json:"code"`
	Message   string `json:"message"`
}

func main() {
	user := flag.String("user", "", "xiaomi account id (phone/email)")
	pass := flag.String("pass", "", "xiaomi account password")
	creds := flag.String("creds", "", "JSON with xiaomi.pass_token / xiaomi.user_id (as stored in settings)")
	region := flag.String("region", "", "cloud region (cn/de/sg/us...)")
	did := flag.String("did", "", "camera did; empty prints the device list")
	ch := flag.Int("ch", 0, "media channel: 0 is the main stream, 1 the sub stream")
	qual := flag.String("q", "hd", "quality hint: hd or sd")
	packets := flag.Int("packets", 40, "how many packets to read")
	sd := flag.Bool("sd", false, "also ask the camera for its SD timeline")
	play := flag.Bool("play", false, "play back the newest SD segment and read from it")
	speed := flag.Int("speed", 1, "SD playback speed (1, 4, 16)")
	timeout := flag.Duration("timeout", 15*time.Second, "packet read deadline")
	flag.Parse()

	if *creds != "" {
		raw, err := os.ReadFile(*creds)
		if err != nil {
			fmt.Fprintln(os.Stderr, "missprobe: read creds:", err)
			os.Exit(1)
		}
		var saved map[string]string
		if err = json.Unmarshal(raw, &saved); err != nil {
			fmt.Fprintln(os.Stderr, "missprobe: parse creds:", err)
			os.Exit(1)
		}
		*pass = saved["xiaomi.pass_token"]
		*user = saved["xiaomi.user_id"]
	}
	if *user == "" || *pass == "" {
		fmt.Fprintln(os.Stderr, "missprobe: need -creds, or -user and -pass")
		os.Exit(2)
	}

	cloud := proto.NewCloud(appID)
	var err error
	if strings.HasPrefix(*pass, "V1:") || strings.HasPrefix(*pass, "V2:") {
		// The account cookie micam already holds. No password prompt, no captcha.
		err = cloud.LoginWithToken(*user, *pass)
	} else {
		err = cloud.Login(*user, *pass)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "missprobe: login:", err)
		os.Exit(1)
	}
	if uid, tok := cloud.UserToken(); tok == "" {
		fmt.Fprintln(os.Stderr, "missprobe: login returned no token for", uid)
		os.Exit(1)
	}

	devices, err := listDevices(cloud, *region)
	if err != nil {
		fmt.Fprintln(os.Stderr, "missprobe: device_list:", err)
		os.Exit(1)
	}
	for _, d := range devices {
		fmt.Printf("device did=%s model=%s name=%q ip=%s online=%v\n",
			d.Did, d.Model, d.Name, d.LocalIP, d.Online)
	}

	if *did == "" {
		return
	}

	var cam device
	for _, d := range devices {
		if d.Did == *did {
			cam = d
		}
	}
	if cam.Did == "" {
		fmt.Fprintln(os.Stderr, "missprobe: did not find", *did)
		os.Exit(1)
	}

	raw, err := missURL(cloud, *region, cam)
	if err != nil {
		fmt.Fprintln(os.Stderr, "missprobe: miss_get_vendor:", err)
		os.Exit(1)
	}
	fmt.Println("url:", redact(raw))

	client, err := miss.NewClient(raw)
	if err != nil {
		fmt.Fprintln(os.Stderr, "missprobe: dial:", err)
		os.Exit(1)
	}
	defer client.Close()

	if err := client.StartMedia(strconv.Itoa(*ch), *qual, "1"); err != nil {
		fmt.Fprintln(os.Stderr, "missprobe: start media:", err)
		os.Exit(1)
	}

	start := time.Now()
	seen := map[uint32]int{}
	var bytes int
	for i := 0; i < *packets; i++ {
		pkt, err := readWithDeadline(client, *timeout)
		if err != nil {
			fmt.Fprintf(os.Stderr, "missprobe: read %d/%d after %s: %v\n",
				i, *packets, time.Since(start).Round(time.Millisecond), err)
			break
		}
		seen[pkt.CodecID]++
		bytes += len(pkt.Payload)
		if i == 0 {
			fmt.Printf("first packet codec=%d seq=%d ts=%d size=%d\n",
				pkt.CodecID, pkt.Sequence, pkt.Timestamp, len(pkt.Payload))
		}
	}
	fmt.Printf("read %d packets, %d bytes, %.1fs, codecs=%v\n",
		total(seen), bytes, time.Since(start).Seconds(), seen)

	if *sd {
		segs, err := client.GetSDTimeline("0")
		if err != nil {
			fmt.Fprintln(os.Stderr, "missprobe: sd timeline:", err)
			os.Exit(1)
		}
		fmt.Printf("sd segments: %d\n", len(segs))
		for i, s := range segs {
			if i == 8 {
				fmt.Println("  ...")
				break
			}
			fmt.Printf("  start=%s dur=%ds type=%d\n",
				time.Unix(int64(s.Start), 0).Format("2006-01-02 15:04:05"),
				s.Duration, s.Type)
		}

		if *play && len(segs) > 0 {
			seg := segs[len(segs)-1]
			from := time.Unix(int64(seg.Start), 0)
			fmt.Printf("playback: %s +%ds speed=%d\n",
				from.Format("2006-01-02 15:04:05"), seg.Duration, *speed)
			if err = client.StartPlayback(int(seg.Start), int(seg.Start+seg.Duration), 0, *speed, "0"); err != nil {
				fmt.Fprintln(os.Stderr, "missprobe: start playback:", err)
				os.Exit(1)
			}
			got := 0
			for i := 0; i < 40; i++ {
				pkt, perr := readWithDeadline(client, *timeout)
				if perr != nil {
					fmt.Fprintf(os.Stderr, "missprobe: playback read %d: %v\n", i, perr)
					break
				}
				got++
				if i < 5 || i%10 == 0 {
					fmt.Printf("  pkt codec=%d ts_s=%d size=%d\n",
						pkt.CodecID, pkt.TimestampS, len(pkt.Payload))
				}
			}
			fmt.Printf("playback packets: %d\n", got)
		}
	}
}

// readWithDeadline exists because Client.ReadPacket blocks until the camera
// sends something. A probe must not hang forever on a camera that never does.
func readWithDeadline(c *miss.Client, d time.Duration) (*miss.Packet, error) {
	type result struct {
		pkt *miss.Packet
		err error
	}
	ch := make(chan result, 1)
	go func() {
		pkt, err := c.ReadPacket()
		ch <- result{pkt, err}
	}()
	select {
	case r := <-ch:
		return r.pkt, r.err
	case <-time.After(d):
		return nil, fmt.Errorf("no packet within %s", d)
	}
}

func total(m map[uint32]int) int {
	n := 0
	for _, v := range m {
		n += v
	}
	return n
}

func listDevices(cloud *proto.Cloud, region string) ([]device, error) {
	res, err := cloud.Request(baseURL(region), "/v2/home/device_list_page", "{}", nil)
	if err != nil {
		return nil, err
	}
	var v struct {
		List []device `json:"list"`
	}
	if err = json.Unmarshal(res, &v); err != nil {
		return nil, fmt.Errorf("parse: %w (%s)", err, truncate(res, 200))
	}
	if len(v.List) == 0 {
		return nil, fmt.Errorf("empty list: %s", truncate(res, 300))
	}
	return v.List, nil
}

// missURL mirrors what go2rtc's internal/xiaomi does: ask the cloud which P2P
// vendor the camera speaks, then hand the client a URL carrying the keys.
func missURL(cloud *proto.Cloud, region string, cam device) (string, error) {
	clientPublic, clientPrivate, err := crypto.GenerateKey()
	if err != nil {
		return "", err
	}

	params := fmt.Sprintf(
		`{"app_pubkey":"%x","did":"%s","support_vendors":"TUTK_CS2_MTP"}`,
		clientPublic, cam.Did,
	)
	res, err := cloud.Request(baseURL(region), "/v2/device/miss_get_vendor", params, nil)
	if err != nil {
		return "", err
	}

	var v vendorReply
	if err = json.Unmarshal(res, &v); err != nil {
		return "", fmt.Errorf("parse: %w (%s)", err, truncate(res, 200))
	}
	if v.Vendor.ID == 0 {
		return "", fmt.Errorf("no vendor: %s", truncate(res, 300))
	}

	uid, _ := cloud.UserToken()
	var b strings.Builder
	fmt.Fprintf(&b, "xiaomi://%s:%s@%s?did=%s&model=%s",
		uid, region, cam.LocalIP, cam.Did, cam.Model)
	fmt.Fprintf(&b, "&client_public=%s&client_private=%s",
		hex.EncodeToString(clientPublic), hex.EncodeToString(clientPrivate))
	fmt.Fprintf(&b, "&device_public=%s&sign=%s", v.PublicKey, v.Sign)
	fmt.Fprintf(&b, "&vendor=%s", vendorName(v.Vendor.ID))
	if v.Vendor.Params.UID != "" {
		fmt.Fprintf(&b, "&uid=%s", v.Vendor.Params.UID)
	}
	if v.Vendor.Params.InitString != "" {
		fmt.Fprintf(&b, "&init_string=%s", v.Vendor.Params.InitString)
	}
	if v.Vendor.Params.CRCKey != "" {
		fmt.Fprintf(&b, "&crc_key=%s", v.Vendor.Params.CRCKey)
	}
	return b.String(), nil
}

func vendorName(id byte) string {
	switch id {
	case 1:
		return "tutk"
	case 3:
		return "agora"
	case 4:
		return "cs2"
	case 6:
		return "mtp"
	}
	return fmt.Sprintf("%d", id)
}

func truncate(b []byte, n int) string {
	if len(b) <= n {
		return string(b)
	}
	return string(b[:n]) + "..."
}

// redact keeps the URL readable in logs without printing the private key.
func redact(raw string) string {
	i := strings.Index(raw, "&client_private=")
	if i < 0 {
		return raw
	}
	j := strings.Index(raw[i+1:], "&")
	if j < 0 {
		return raw[:i] + "&client_private=…"
	}
	return raw[:i] + "&client_private=…" + raw[i+1+j:]
}
