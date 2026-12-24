import { describe, it, expect } from 'vitest';
import fc from 'fast-check';
import {
  splitNmcli, parseNmcliWifiList, nmQualityToDbm, parseProcNetWireless, parseIwLink, freqToChannel, bandOf,
  parsePingAverage, parsePingTimes, parseProcNetRoute, parseProcNetDev, isVirtualInterface, parseResolvConf,
  parseResolvectlDns, escapeWifiValue, wifiQrPayload,
} from '../src/utils/parse.js';

describe('splitNmcli', () => {
  it('keeps escaped colons inside a field (BSSIDs)', () => {
    expect(splitNmcli('*:Home:59:149:5745 MHz:WPA2:AA\\:BB\\:CC\\:DD\\:EE\\:FF')).toEqual([
      '*', 'Home', '59', '149', '5745 MHz', 'WPA2', 'AA:BB:CC:DD:EE:FF',
    ]);
  });
  it('unescapes backslashes', () => {
    expect(splitNmcli('a\\\\b:c')).toEqual(['a\\b', 'c']);
  });
  it('round-trips any fields escaped the way nmcli does', () => {
    const esc = (s: string) => s.replace(/([\\:])/g, '\\$1');
    fc.assert(fc.property(fc.array(fc.string(), { minLength: 1, maxLength: 6 }), fields => {
      expect(splitNmcli(fields.map(esc).join(':'))).toEqual(fields);
    }));
  });
});

describe('parseNmcliWifiList', () => {
  const out = [
    '*:Home/0:59:149:5745 MHz:WPA2:E6\\:F7\\:5B\\:12\\:86\\:E0',
    ' :Neighbour:40:1:2412 MHz:WPA1 WPA2:11\\:22\\:33\\:44\\:55\\:66',
    ' :Cafe\\:Guest:20:6:2437 MHz:--:AA\\:AA\\:AA\\:AA\\:AA\\:AA',
  ].join('\n');
  const list = parseNmcliWifiList(out);
  it('finds the network in use, with its real security and BSSID', () => {
    const active = list.find(e => e.inUse)!;
    expect(active).toMatchObject({ ssid: 'Home/0', signalPercent: 59, channel: 149, freqMhz: 5745, security: 'WPA2', bssid: 'E6:F7:5B:12:86:E0' });
  });
  it('handles SSIDs with colons and open networks', () => {
    expect(list[2]).toMatchObject({ ssid: 'Cafe:Guest', security: '', inUse: false });
  });
});

describe('signal conversions', () => {
  it('inverts the NetworkManager quality scale', () => {
    expect(nmQualityToDbm(100)).toBe(-40);
    expect(nmQualityToDbm(0)).toBe(-100);
    expect(nmQualityToDbm(50)).toBe(-70);
    expect(nmQualityToDbm(150)).toBe(-40);
  });
  it('reads dBm from /proc/net/wireless', () => {
    const out = `Inter-| sta-|   Quality        |   Discarded packets               | Missed | WE
 face | tus | link level noise |  nwid  crypt   frag  retry   misc | beacon | 22
wlp13s0f3u1i2: 0000   53.  -57.  -256        0      0      0      0      0        0`;
    expect(parseProcNetWireless(out)).toEqual({ wlp13s0f3u1i2: -57 });
  });
  it('converts unsigned driver levels', () => {
    expect(parseProcNetWireless('wlan0: 0000   46.  192.  0  0 0 0 0 0 0')).toEqual({ wlan0: -64 });
  });
  it('parses iw link', () => {
    const out = `Connected to aa:bb:cc:dd:ee:ff (on wlan0)
\tSSID: HomeOffice
\tfreq: 5180
\tsignal: -61 dBm
\ttx bitrate: 433.3 MBit/s VHT-MCS 9 80MHz`;
    expect(parseIwLink(out)).toEqual({ ssid: 'HomeOffice', signal: -61, freqMhz: 5180, bitrate: '433.3 MBit/s' });
  });
  it('maps frequencies to channels and bands', () => {
    expect(freqToChannel(2412)).toBe(1);
    expect(freqToChannel(2484)).toBe(14);
    expect(freqToChannel(5745)).toBe(149);
    expect(freqToChannel(5975)).toBe(5);
    expect(bandOf(6)).toBe('2.4');
    expect(bandOf(36)).toBe('5');
    expect(bandOf(5, 5975)).toBe('6');
  });
});

describe('ping parsing', () => {
  it('Linux summary', () => {
    expect(parsePingAverage('3 packets transmitted, 3 received\nrtt min/avg/max/mdev = 10.1/12.6/15.2/2.0 ms')).toBe(13);
  });
  it('macOS summary', () => {
    expect(parsePingAverage('round-trip min/avg/max/stddev = 9.802/11.402/13.001/1.306 ms')).toBe(11);
  });
  it('Windows in English and Spanish', () => {
    expect(parsePingAverage('    Minimum = 10ms, Maximum = 14ms, Average = 12ms')).toBe(12);
    expect(parsePingAverage('    Mínimo = 3ms, Máximo = 9ms, Media = 5ms')).toBe(5);
  });
  it('per-reply times in several languages', () => {
    expect(parsePingTimes('64 bytes from 1.1.1.1: icmp_seq=1 ttl=57 time=12.3 ms')).toEqual([12.3]);
    expect(parsePingTimes('Respuesta desde 1.1.1.1: bytes=32 tiempo=8ms TTL=57')).toEqual([8]);
    expect(parsePingTimes('Reply from 192.168.1.1: bytes=32 time<1ms TTL=64')).toEqual([1]);
  });
  it('returns null when nothing answered', () => {
    expect(parsePingAverage('3 packets transmitted, 0 received, 100% packet loss')).toBeNull();
    expect(parsePingAverage('')).toBeNull();
  });
});

describe('routes and counters', () => {
  const route = `Iface\tDestination\tGateway \tFlags\tRefCnt\tUse\tMetric\tMask\t\tMTU\tWindow\tIRTT
docker0\t000011AC\t00000000\t0001\t0\t0\t0\t0000FFFF\t0\t0\t0
eth0\t00000000\t0101A8C0\t0003\t0\t0\t100\t00000000\t0\t0\t0
wlan0\t00000000\t0100A8C0\t0003\t0\t0\t600\t00000000\t0\t0\t0`;
  it('picks the default route with the lowest metric', () => {
    expect(parseProcNetRoute(route)).toBe('eth0');
  });
  it('parses /proc/net/dev', () => {
    const dev = `Inter-|   Receive                                                |  Transmit
 face |bytes    packets errs drop fifo frame compressed multicast|bytes    packets errs drop fifo colls carrier compressed
    lo:  100 1 0 0 0 0 0 0  100 1 0 0 0 0 0 0
 wlan0: 5000 10 0 0 0 0 0 0  3000 9 0 0 0 0 0 0`;
    expect(parseProcNetDev(dev)).toEqual({ lo: { rx: 100, tx: 100 }, wlan0: { rx: 5000, tx: 3000 } });
  });
  it('recognises virtual interfaces', () => {
    for (const n of ['lo', 'docker0', 'veth12ab', 'br-3f2', 'tailscale0', 'wg0', 'virbr0']) expect(isVirtualInterface(n)).toBe(true);
    for (const n of ['wlan0', 'wlp13s0', 'eth0', 'enp3s0', 'en0']) expect(isVirtualInterface(n)).toBe(false);
  });
});

describe('DNS parsing', () => {
  it('reads IPv4 and IPv6 nameservers without duplicates', () => {
    expect(parseResolvConf('# x\nnameserver 1.1.1.1\nnameserver 2606:4700:4700::1111\nnameserver 1.1.1.1\nnameserver fe80::1%wlan0\n'))
      .toEqual(['1.1.1.1', '2606:4700:4700::1111', 'fe80::1']);
  });
  it('reads resolvectl output', () => {
    const out = 'Global:\nLink 2 (enp3s0):\nLink 3 (wlan0): 192.168.1.1 8.8.8.8#dns.google\nLink 4 (tun0): 10.0.0.1';
    expect(parseResolvectlDns(out)).toEqual(['192.168.1.1', '8.8.8.8', '10.0.0.1']);
  });
});

describe('Wi-Fi QR payload', () => {
  it('escapes special characters', () => {
    expect(escapeWifiValue('a;b,c:d\\e"f')).toBe('a\\;b\\,c\\:d\\\\e\\"f');
    expect(wifiQrPayload('My;Net', 'p:ss', 'WPA2')).toBe(String.raw`WIFI:T:WPA;S:My\;Net;P:p\:ss;;`);
  });
  it('uses nopass without a password and WEP when reported', () => {
    expect(wifiQrPayload('Open', '', '')).toBe('WIFI:T:nopass;S:Open;;');
    expect(wifiQrPayload('Old', 'abcde', 'WEP')).toBe('WIFI:T:WEP;S:Old;P:abcde;;');
  });
  it('never lets a value break out of its field', () => {
    const unescape = (s: string) => s.replace(/\\(.)/g, '$1');
    fc.assert(fc.property(fc.string({ minLength: 1 }), fc.string({ minLength: 1 }), (ssid, pw) => {
      const p = wifiQrPayload(ssid, pw, 'WPA2');
      // Split on unescaped ';' only.
      const fields = p.slice('WIFI:'.length).match(/(?:\\.|[^;\\])*;/g)!.map(f => f.slice(0, -1));
      expect(fields[0]).toBe('T:WPA');
      expect(unescape(fields[1].slice(2))).toBe(ssid);
      expect(unescape(fields[2].slice(2))).toBe(pw);
    }));
  });
});
