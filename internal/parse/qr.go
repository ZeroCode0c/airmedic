package parse

import "strings"

var wifiEscaper = strings.NewReplacer(`\`, `\\`, `;`, `\;`, `,`, `\,`, `:`, `\:`, `"`, `\"`)

// EscapeWifi escapes a value for a `WIFI:` QR payload (`\ ; , : "`).
func EscapeWifi(s string) string { return wifiEscaper.Replace(s) }

// WifiAuthType is WPA, WEP or nopass. WPA2/WPA3/SAE all use T:WPA.
func WifiAuthType(security, password string) string {
	if password == "" {
		return "nopass"
	}
	if strings.Contains(strings.ToLower(security), "wep") {
		return "WEP"
	}
	return "WPA"
}

// WifiQRPayload builds the `WIFI:` payload phone cameras understand.
func WifiQRPayload(ssid, password, security string, hidden bool) string {
	auth := WifiAuthType(security, password)
	s := "WIFI:T:" + auth + ";S:" + EscapeWifi(ssid) + ";"
	if auth != "nopass" {
		s += "P:" + EscapeWifi(password) + ";"
	}
	if hidden {
		s += "H:true;"
	}
	return s + ";"
}
