import { describe, it, expect } from 'vitest';
import { assistantText, redactSecrets } from '../utils/assistant';

const MIKROTIK = String.raw`/interface wireless security-profiles
add authentication-types=wpa-psk,wpa2-psk mode=dynamic-keys name=casa wpa2-pre-shared-key=SEGREDO1
/interface pppoe-client
add interface=ether1 name=pppoe password=SEGR\
    EDO2 user=cliente@isp
/interface wireguard
add name=wg0 private-key="SEGREDO3="
/interface wireguard peers
add preshared-key="SEGREDO4=" public-key="chavepublica="
/ip ipsec identity
add peer=filial secret="SEGREDO5 com \"aspas\" SEGREDO5"
/ppp secret
add name=joao password=SEGREDO6,x;y service=l2tp
/snmp community
set [ find default=yes ] addresses=10.0.0.0/24 name=SEGREDO7
/ip firewall mangle
add chain=forward passthrough=yes comment="senha do wifi SEGREDO8"
/system script
add name=backup source=":local token \"SEGREDO9\"\r\
    \n/tool fetch url=\"ftp://admin:SEGREDO10@10.0.0.2/a\""
/radius
add address=10.0.0.9 secret=SEGREDO11`;

const OTHERS = String.raw`enable secret 5 $1$SEGREDO1
username admin password 7 SEGREDO2
snmp-server community SEGREDO3 RO
app.exe --password SEGREDO4 --port 80
{"ssid":"loja","x_passphrase":"SEGREDO5","api_key": "SEGREDO6"}
psk: SEGREDO7
-----BEGIN RSA PRIVATE KEY-----
SEGREDO8
-----END RSA PRIVATE KEY-----`;

// Huawei, Cisco, OpenWrt, EdgeOS, pfSense/Windows (XML), YAML, conexão de banco e cabeçalho HTTP
const BRANDS = String.raw`local-user admin password irreversible-cipher $1c$SEGREDO1$
snmp-agent community read cipher %^%#SEGREDO2
tacacs-server host 10.0.0.5 key 7 SEGREDO3
wpa-psk ascii 0 SEGREDO4
	option key 'SEGREDO5 com espaço SEGREDO5'
	option password 'SEGREDO6'
encrypted-password $6$SEGREDO7
pre-shared-secret "SEGREDO8 SEGREDO8"
<pre-shared-key>SEGREDO9</pre-shared-key><keyMaterial>SEGREDO10</keyMaterial>
password: "SEGREDO11 SEGREDO11"
password = "SEGREDO12 SEGREDO12"
Server=db;User Id=sa;Pwd=SEGREDO13;Database=loja
Authorization: Bearer SEGREDO14
set password='SEGREDO15 SEGREDO15'`;

describe('levar o atendimento ao Claude', () => {
  it('tira senhas e chaves da configuração de um MikroTik e mantém o resto', () => {
    const clean = redactSecrets(MIKROTIK);
    expect(clean).not.toMatch(/SEGR|EDO\d/);
    for (const kept of [
      'mode=dynamic-keys name=casa',
      'user=cliente@isp',
      'public-key="chavepublica="',
      'add name=joao',
      'service=l2tp',
      'addresses=10.0.0.0/24',
      'chain=forward passthrough=yes',
      '@10.0.0.2/a',
      'add address=10.0.0.9',
    ]) {
      expect(clean).toContain(kept);
    }
  });

  it('tira senhas de outros formatos', () => {
    const clean = redactSecrets(OTHERS);
    expect(clean).not.toContain('SEGREDO');
    expect(clean).toContain('username admin');
    expect(clean).toContain('"ssid":"loja"');
    expect(clean).toContain('--port 80');
  });

  it('tira senhas de outras marcas e programas', () => {
    const left = redactSecrets(BRANDS).split('\n').filter((line) => line.includes('SEGREDO'));
    expect(left).toEqual([]);
  });

  it('não estraga um diagnóstico comum', () => {
    const report = '## Rede\nRealtek: IP 192.168.0.2; gateway 192.168.0.1; DNS 1.1.1.1\nC: 158 GB livres de 476 GB\nChave do registro: HKLM\\Software';
    expect(redactSecrets(report)).toBe(report);
  });

  it('monta um texto só, já limpo', () => {
    const text = assistantText('## Sistema\nWindows 11', ' /ppp secret\nadd name=joao password=SEGREDO ');
    expect(text).toContain('## Sistema\nWindows 11');
    expect(text).toContain('## Configuração do roteador\n/ppp secret');
    expect(text).not.toContain('SEGREDO');
    expect(assistantText('## Sistema', '  ')).not.toContain('roteador');
  });
});
