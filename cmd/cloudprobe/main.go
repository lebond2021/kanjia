// Command cloudprobe checks whether the MIoT spec RPC works with a passToken
// derived session. It is a development tool: PTZ needs this endpoint.
package main

import (
	"bytes"
	"crypto/rc4"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"sort"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	accountHost = "https://account.xiaomi.com"
	apiHost     = "https://api.io.mi.com"
	appUA       = "APP/com.xiaomi.smarthome APPV/10.0.0 (Linux; U; Android 14; zh_CN; 23116PN5BC; Build/UKQ1.230804.001)"
	deviceID    = "wb_9f3c1a7e5b2d4860"
)

func main() {
	pass := flag.String("pass-token", os.Getenv("KANJIA_PASS_TOKEN"), "xiaomi passToken")
	user := flag.String("user-id", os.Getenv("KANJIA_USER_ID"), "xiaomi numeric user id")
	did := flag.String("did", "1036357973", "device id")
	method := flag.String("method", "get_properties", "rpc method")
	scan := flag.Bool("scan", false, "scan siid/piid pairs")
	params := flag.String("params", `[{"did":"1036357973","siid":6,"piid":12}]`, "rpc params json")
	flag.Parse()

	jar, _ := cookiejar.New(nil)
	client := &http.Client{Jar: jar, Timeout: 20 * time.Second, CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) >= 6 {
			return http.ErrUseLastResponse
		}
		return nil
	}}

	// 1. serviceLogin with sid=xiaomiio: that is the service the miot RPC uses.
	u := accountHost + "/pass/serviceLogin?sid=xiaomiio&_json=true"
	req, _ := http.NewRequest("GET", u, nil)
	req.Header.Set("User-Agent", appUA)
	req.Header.Set("Cookie", fmt.Sprintf("passToken=%s; userId=%s", *pass, *user))
	res, err := client.Do(req)
	if err != nil {
		fmt.Println("serviceLogin:", err)
		return
	}
	body, _ := io.ReadAll(res.Body)
	res.Body.Close()
	var login struct {
		Code      int    `json:"code"`
		Message   string `json:"message"`
		Ssecurity string `json:"ssecurity"`
		Location  string `json:"location"`
	}
	_ = json.Unmarshal(bytes.TrimPrefix(body, []byte("&&&START&&&")), &login)
	fmt.Printf("serviceLogin: http=%d code=%d msg=%q ssecurity=%d bytes location=%v\n",
		res.StatusCode, login.Code, login.Message, len(login.Ssecurity), login.Location != "")

	serviceToken := ""
	for _, c := range jar.Cookies(mustURL(accountHost)) {
		if c.Name == "serviceToken" {
			serviceToken = c.Value
		}
	}
	// The serviceToken for the API host is minted by the STS hop, so it only
	// shows up after following login.Location.
	if login.Location != "" {
		lreq, _ := http.NewRequest("GET", login.Location, nil)
		lreq.Header.Set("User-Agent", appUA)
		// The STS hop rejects the request unless a deviceId cookie is present.
		lreq.Header.Set("Cookie", "deviceId="+deviceID)
		lres, lerr := client.Do(lreq)
		if lerr != nil {
			fmt.Println("sts:", lerr)
		} else {
			io.Copy(io.Discard, lres.Body)
			lres.Body.Close()
			fmt.Printf("sts: http=%d\n", lres.StatusCode)
		}
		for _, host := range []string{accountHost, "https://sts.api.io.mi.com", apiHost} {
			for _, c := range jar.Cookies(mustURL(host)) {
				if c.Name == "serviceToken" && c.Value != "" {
					serviceToken = c.Value
				}
			}
		}
	}
	fmt.Printf("cookies: serviceToken=%d bytes\n", len(serviceToken))
	if login.Ssecurity == "" || serviceToken == "" {
		fmt.Println("missing ssecurity or serviceToken")
		return
	}

	// 2. signed RPC
	path := "/home/rpc/" + *did
	payload, _ := json.Marshal(map[string]any{"method": *method, "params": json.RawMessage(*params)})
	// ssecurity arrives base64-encoded; the signer needs the raw bytes.
	sec, derr := base64.StdEncoding.DecodeString(login.Ssecurity)
	if derr != nil {
		fmt.Println("ssecurity decode:", derr)
		return
	}
	form, sn := sign(sec, path, string(payload))
	req, _ = http.NewRequest("POST", apiHost+"/app"+path, strings.NewReader(form.Encode()))
	req.Header.Set("User-Agent", appUA)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Cookie", fmt.Sprintf("userId=%s; serviceToken=%s; deviceId=%s", *user, serviceToken, "mico.238f5e90def1552cb51846a80ae67325"))
	res, err = client.Do(req)
	if err != nil {
		fmt.Println("rpc:", err)
		return
	}
	raw, _ := io.ReadAll(res.Body)
	res.Body.Close()
	fmt.Printf("rpc: http=%d bytes=%d\n", res.StatusCode, len(raw))
	if res.StatusCode != 200 {
		fmt.Printf("body: %s\n", raw)
		return
	}
	if plain, err := rc4crypt(sn, raw); err == nil {
		if utf8.Valid(plain) {
			fmt.Println("plain:", string(plain))
		} else {
			fmt.Printf("plain(bin): %q\n", plain[:64])
		}
	}
	if dec, err := base64.StdEncoding.DecodeString(string(raw)); err == nil {
		if plain2, err2 := rc4crypt(sn, dec); err2 == nil {
			fmt.Println("plain(b64):", string(plain2))
		}
	}
	fmt.Printf("raw(head): %q\n", raw[:min(80, len(raw))])

	if *scan {
		scanSpec(sec, serviceToken, *user, *did)
	}
}

// scan walks the plausible siid/piid and siid/aiid pairs and prints the ones the
// device actually knows about. -4003 means "no such property/action".
func scanSpec(sec []byte, token, user, did string) {
	client := &http.Client{Timeout: 15 * time.Second}
	call := func(payload map[string]any) string {
		body, _ := json.Marshal(payload)
		form, sn := sign(sec, "/home/rpc/"+did, string(body))
		req, _ := http.NewRequest("POST", apiHost+"/app/home/rpc/"+did, strings.NewReader(form.Encode()))
		req.Header.Set("User-Agent", appUA)
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("Cookie", fmt.Sprintf("userId=%s; serviceToken=%s; deviceId=%s", user, token, deviceID))
		res, err := client.Do(req)
		if err != nil {
			return "err:" + err.Error()
		}
		raw, _ := io.ReadAll(res.Body)
		res.Body.Close()
		dec, err := base64.StdEncoding.DecodeString(string(raw))
		if err != nil {
			return "raw:" + string(raw)
		}
		plain, err := rc4crypt(sn, dec)
		if err != nil {
			return "dec:" + err.Error()
		}
		return string(plain)
	}

	fmt.Println("== get_properties siid 2..8, piid 1..12 ==")
	for siid := 2; siid <= 8; siid++ {
		var props []map[string]any
		for piid := 1; piid <= 12; piid++ {
			props = append(props, map[string]any{"did": did, "siid": siid, "piid": piid})
		}
		out := call(map[string]any{"method": "get_properties", "params": props})
		fmt.Printf("siid=%d: %s\n", siid, trim(out, 700))
	}

	fmt.Println("== action siid 2..8, aiid 1..3 ==")
	for siid := 2; siid <= 8; siid++ {
		for aiid := 1; aiid <= 3; aiid++ {
			out := call(map[string]any{"method": "action", "params": []map[string]any{{"did": did, "siid": siid, "aiid": aiid, "in": []any{}}}})
			if !strings.Contains(out, "-4003") && !strings.Contains(out, "-4004") {
				fmt.Printf("siid=%d aiid=%d: %s\n", siid, aiid, trim(out, 400))
			}
		}
	}
	fmt.Println("scan done")
}

func trim(s string, n int) string {
	if len(s) > n {
		return s[:n] + "..."
	}
	return s
}

func mustURL(s string) *url.URL { u, _ := url.Parse(s); return u }

func sign(ssecurity []byte, path, data string) (url.Values, []byte) {
	nonce := make([]byte, 12)
	binary.BigEndian.PutUint64(nonce[:8], uint64(time.Now().UnixNano()))
	binary.BigEndian.PutUint32(nonce[8:], uint32(time.Now().Unix()/60))
	h := sha256.New()
	h.Write(ssecurity)
	h.Write(nonce)
	sn := h.Sum(nil)

	form := url.Values{"data": {data}}
	form.Set("rc4_hash__", signature("POST", path, form, sn))
	for _, k := range []string{"data", "rc4_hash__"} {
		ct, _ := rc4crypt(sn, []byte(form.Get(k)))
		form.Set(k, base64.StdEncoding.EncodeToString(ct))
	}
	form.Set("signature", signature("POST", path, form, sn))
	form.Set("_nonce", base64.StdEncoding.EncodeToString(nonce))
	return form, sn
}

func signature(method, path string, values url.Values, sn []byte) string {
	keys := make([]string, 0, len(values))
	for k := range values {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	s := method + "&" + path
	for _, k := range keys {
		s += "&" + k + "=" + values.Get(k)
	}
	s += "&" + base64.StdEncoding.EncodeToString(sn)
	sum := sha1.Sum([]byte(s))
	return base64.StdEncoding.EncodeToString(sum[:])
}

func rc4crypt(key, data []byte) ([]byte, error) {
	c, err := rc4.NewCipher(key)
	if err != nil {
		return nil, err
	}
	drop := make([]byte, 1024)
	c.XORKeyStream(drop, drop)
	out := make([]byte, len(data))
	c.XORKeyStream(out, data)
	return out, nil
}
