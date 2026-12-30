# Infraestrutura VeloDesk (VPS Staycloud)

Este diretório contém os manifestos e arquivos de configuração para provisionamento do servidor de sinalização WebRTC (`velodesk-server`) e do servidor STUN/TURN Relay (`coturn`) na VPS da Staycloud.

---

## 1. Topologia de Rede & Portas

| Porta | Protocolo | Serviço | Descrição |
| :--- | :--- | :--- | :--- |
| `3478` | UDP & TCP | Coturn (STUN/TURN) | Descoberta de IP público e relay P2P |
| `5349` | TCP | Coturn (TURN TLS) | Conexões de relay seguras (sem conflito com o Traefik na `443`) |
| `49152-65535` | UDP | Coturn Dynamic Relay | Faixa de portas dinâmicas para encaminhamento RTP |
| `127.0.0.1:8080` | TCP (HTTP/WS) | Signaling & Hub (`velodesk-server`) | API REST, sinalização SDP/ICE, Hub WS e interface Web, publicados pelo proxy TLS |

O PostgreSQL não publica porta: use `docker exec -it velodesk-postgres psql -U velodesk`. O relógio vem do host; confira com `timedatectl`.

---

## 2. Deploy Rápido na VPS Staycloud

### Pré-requisitos
* Docker e Docker Compose instalados no host Linux.
* Hostname apontando para o IP da VPS (ex: `turn.velodesk.staycloud.com`).

### Passo a Passo

1. **Configuração de Otimização de Kernel (sysctl):**
   ```bash
   sudo cat <<EOF >> /etc/sysctl.conf
   net.core.rmem_max = 16777216
   net.core.wmem_max = 16777216
   net.core.rmem_default = 262144
   net.core.wmem_default = 262144
   net.core.netdev_max_backlog = 100000
   net.ipv4.udp_rmem_min = 8192
   net.ipv4.udp_wmem_min = 8192
   net.ipv4.ip_local_port_range = 1024 65535
   fs.file-max = 1000000
   EOF
   sudo sysctl -p
   ```

2. **Configuração do `.env`:**
   ```bash
   cp .env.example .env
   # Preencha os segredos em branco e o domínio da VPS
   nano .env
   ```
   *O `docker compose` recusa subir se faltar algum segredo.*

3. **Subir os containers:**
   ```bash
   docker compose up -d --build
   ```

4. **Verificar os logs:**
   ```bash
   docker compose logs -f
   ```

---

## 3. Validação STUN/TURN com Trickle ICE

Para validar se o STUN e o TURN Relay estão operando corretamente e passando por firewalls:

1. Acesse a ferramenta oficial do consórcio WebRTC:  
   👉 [https://webrtc.github.io/samples/src/content/peerconnection/trickle-ice/](https://webrtc.github.io/samples/src/content/peerconnection/trickle-ice/)
2. Gere na VPS uma credencial efêmera de 1 hora:
   ```bash
   u="$(( $(date +%s) + 3600 )):trickle-test"; echo "username: $u"
   echo "credential: $(printf %s "$u" | openssl dgst -sha1 -hmac "$TURN_SECRET" -binary | base64)"
   ```
3. No Trickle ICE:
   * **STUN Server:** adicione `stun:IP_DA_VPS:3478` e clique em *Gather candidates*. Deve aparecer o candidato do tipo `srflx` (indica descoberta bem-sucedida do seu IP externo).
   * **TURN Server:** adicione `turn:IP_DA_VPS:3478?transport=udp`, preencha o `username` e a `credential` (gerados acima) e clique em *Gather candidates*. Deve aparecer o candidato do tipo `relay` (indica que a VPS está pronta para contornar redes com NAT simétrico).
