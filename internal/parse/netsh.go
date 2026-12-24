package parse

import (
	"regexp"
	"strconv"
	"strings"

	"github.com/ZeroCode0c/airmedic/internal/report"
)

// Localised netsh field names (en, es, fr, de, pt). Order matters: first match wins.
var (
	NetshName     = []string{"Name", "Nombre", "Nom", "Nome"}
	NetshSSID     = []string{"SSID"}
	NetshBSSID    = []string{"BSSID", "AP BSSID"}
	NetshSignal   = []string{"Signal", "Señal", "Signalqualität", "Sinal"}
	NetshChannel  = []string{"Channel", "Canal", "Kanal"}
	NetshBand     = []string{"Band", "Banda", "Bande"}
	NetshAuth     = []string{"Authentication", "Autenticación", "Authentification", "Authentifizierung", "Autenticação"}
	NetshRadio    = []string{"Radio type", "Tipo de radio", "Type de radio", "Funktyp", "Tipo de rádio"}
	NetshKey      = []string{"Key Content", "Contenido de la clave", "Contenu de la clé", "Schlüsselinhalt", "Conteúdo da Chave"}
	netshProfiles = regexp.MustCompile(`(?im)^\s*(?:All User Profile|Perfil de todos los usuarios|Profil Tous les utilisateurs|Profil für alle Benutzer|Todos os Perfis de Usuários|Current User Profile|Perfil de usuario actual)\s*:\s*(.+?)\s*$`)
)

// NetshField returns the value of the first field whose (localised) name matches.
func NetshField(out string, names ...string) string {
	for _, n := range names {
		re := regexp.MustCompile(`(?im)^\s*` + regexp.QuoteMeta(n) + `\s*:\s*(.+?)\s*$`)
		if m := re.FindStringSubmatch(out); m != nil {
			return m[1]
		}
	}
	return ""
}

// PercentToDBm maps Windows' 0–100 % linearly to -100…-50 dBm.
func PercentToDBm(pct int) int { return int(roundHalfUp(float64(pct)/2 - 100)) }

var (
	reNetshSig = regexp.MustCompile(`(?i)^\s*(?:` + strings.Join(NetshSignal, "|") + `)\s*:\s*(\d+)\s*%`)
	reNetshCh  = regexp.MustCompile(`(?i)^\s*(?:` + strings.Join(NetshChannel, "|") + `)\s*:\s*(\d+)`)
)

// NetshNeighbors reads per-BSSID signal and channel from
// `netsh wlan show networks mode=bssid`, in any language.
func NetshNeighbors(out string) []report.Neighbor {
	res := []report.Neighbor{}
	var sig *int
	for _, line := range lines(out) {
		if m := reNetshSig.FindStringSubmatch(line); m != nil {
			p, _ := strconv.Atoi(m[1])
			sig = ptr(PercentToDBm(p))
		}
		if m := reNetshCh.FindStringSubmatch(line); m != nil {
			ch, _ := strconv.Atoi(m[1])
			res = append(res, report.Neighbor{Channel: ch, SignalDBm: sig})
			sig = nil
		}
	}
	return res
}

// NetshBandOf reads the "Band" field ("2.4 GHz", "5 GHz", "6 GHz").
func NetshBandOf(v string) string {
	switch {
	case regexp.MustCompile(`2[.,]4`).MatchString(v):
		return "2.4"
	case regexp.MustCompile(`\b5\b`).MatchString(v):
		return "5"
	case regexp.MustCompile(`\b6\b`).MatchString(v):
		return "6"
	}
	return ""
}

// NetshProfiles lists the saved profiles of `netsh wlan show profiles`.
func NetshProfiles(out string) []string {
	var names []string
	for _, m := range netshProfiles.FindAllStringSubmatch(out, -1) {
		names = append(names, m[1])
	}
	return names
}
