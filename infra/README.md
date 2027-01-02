# Deploy do VeloDesk na VPS (EasyPanel)

> No ar desde 2026-12-30 com EasyPanel 2.33.1 (passos 1 a 7). Backup instalado e restauração testada em banco temporário no mesmo dia. Não escreva aqui IP, senha ou token: o repositório é público.

| Porta | Quem usa | Como abre |
| :--- | :--- | :--- |
| `443/tcp` | Painel, API e `/ws` | Traefik do EasyPanel, já aberta |
| `3478/udp` e `3478/tcp` | Coturn | UFW |
| `50000-50999/udp` | Vídeo retransmitido pelo Coturn | UFW |

Postgres e servidor não publicam porta. TURN com TLS não existe ainda: redes que só liberam a `443` não conectam.

## 1. Antes de começar

1. Escolha o domínio. Para o primeiro teste serve um subdomínio do domínio padrão do EasyPanel (`velodesk.<id>.easypanel.host`), que já tem certificado. Para clientes, use o seu, com registro **A** para a VPS, sem `AAAA` e sem proxy na frente (Cloudflare em "DNS only"). O endereço vai dentro do executável: mudar depois obriga a redistribuir o agente.
2. O EasyPanel baixa o código do GitHub: a versão a publicar precisa estar lá.
3. Gere os segredos e guarde uma cópia fora da VPS:
   ```bash
   for s in POSTGRES_PASSWORD JWT_SECRET AUDIT_MASTER_KEY TURN_SECRET ADMIN_INITIAL_PASSWORD; do echo "$s=$(openssl rand -hex 32)"; done
   ```

## 2. Conferir a VPS (só leitura)

```bash
free -h; df -h /; ss -tulpn | grep -E ':(3478|50[0-9]{3})\b'
docker service ls
docker service inspect easypanel-traefik --format '{{json .Endpoint.Ports}}'
```

A porta `3478` precisa estar livre: dois Coturn com segredos diferentes na mesma porta derrubam conexões ao acaso. Se houver o de teste (`velodesk-dev`), pare-o antes, sem apagar: `docker compose -p velodesk-dev stop`.

O `PublishMode` das portas do Traefik precisa ser `host`. Em `ingress`, todos os visitantes chegam com o mesmo IP, e dez senhas erradas de qualquer um bloqueiam o login de todos por 15 minutos.

## 3. Firewall

Pule se `ufw status` já mostrar `3478` e uma faixa UDP que inclua `50000:50999`.

```bash
ufw allow 3478/udp comment 'VeloDesk TURN'
ufw allow 3478/tcp comment 'VeloDesk TURN'
ufw allow 50000:50999/udp comment 'VeloDesk relay'
```

Para desfazer: `ufw delete allow 3478/udp` e o mesmo para as outras duas.

## 4. Criar o serviço no EasyPanel

1. Projeto `velodesk`, serviço do tipo **Compose**, origem **Git**.
2. Build Path `/infra`; arquivo `docker-compose.yml`.
3. Ambiente: preencha as variáveis de `.env.example` e ligue **Create .env file**. Faltando uma, o Compose recusa subir.
4. Domínio: o EasyPanel cria um apontando para a porta `80`. Edite para o seu host, serviço `velodesk-signaling`, porta `8080`, HTTP, com HTTPS ligado.
5. Deploy.

O EasyPanel só altera a rede dos serviços que têm domínio, por isso o Coturn pode ficar na rede do host.

## 5. Verificar

```bash
curl -fsS https://SEU_DOMINIO/api/v1/health
curl -s -o /dev/null -w '%{http_code}\n' https://SEU_DOMINIO/ws   # 401: chegou ao servidor
ss -tulpn | grep -E ':(5432|8080)\b'                              # nada do VeloDesk
```

1. Entre como `admin@velodesk.com`, crie uma empresa e entre como administrador dela. O painel tem de continuar aberto: é o primeiro teste com conexões simultâneas em um Postgres comum.
2. Na auditoria da empresa, o `ip` do `AUTH_LOGIN` tem de ser o seu endereço público, não `10.x` nem `172.x`.
3. Teste o relay no [Trickle ICE](https://webrtc.github.io/samples/src/content/peerconnection/trickle-ice/) com `turn:SEU_DOMINIO:3478`. Tem de aparecer um candidato `relay`. Credencial de 1 hora, com `TURN_SECRET` definido no terminal:
   ```bash
   u="$(( $(date +%s) + 3600 )):teste"; echo "$u"
   printf %s "$u" | openssl dgst -sha1 -hmac "$TURN_SECRET" -binary | base64
   ```

## 6. Publicar o agente

**A chave, uma vez só.** Ela é criada no seu computador e nunca vai para a VPS nem para o repositório. Guarde uma cópia fora dele: sem ela, os computadores não aceitam mais atualização. O comando mostra a parte pública, usada em toda compilação:

```powershell
cd server; go run ./cmd/assinar-agente -criar-chave
```

**A cada versão**, aumente `version` em `agent/Cargo.toml`, compile no Windows com o endereço e a chave pública embutidos e assine. A ferramenta abre o executável com `--version` para ler o número, e se recusa a assinar um que não conheça a chave, porque ele nunca mais se atualizaria:

```powershell
cd agent
$env:VELODESK_SERVER_URL="wss://SEU_DOMINIO/ws"; $env:VELODESK_UPDATE_KEY="CHAVE_PUBLICA"; cargo build --release
Select-String -Path target\release\velodesk-agent.exe -Pattern "wss://SEU_DOMINIO/ws" -SimpleMatch -Quiet
cd ..\server; go run ./cmd/assinar-agente ..\agent\target\release\velodesk-agent.exe
```

O `Select-String` tem de responder `True`. Envie os dois arquivos com outro nome e troque-os juntos no fim:

```powershell
scp ..\agent\target\release\velodesk-agent.exe root@SEU_DOMINIO:/opt/velodesk/agent/novo.exe
scp ..\agent\target\release\velodesk-agent.json root@SEU_DOMINIO:/opt/velodesk/agent/novo.json
ssh root@SEU_DOMINIO "cd /opt/velodesk/agent && mv novo.exe velodesk-agent.exe && mv novo.json velodesk-agent.json"
```

O link de cadastro do painel entrega esse executável. Sem certificado de assinatura, o Windows avisa que o programa é desconhecido.

O servidor oferece a versão descrita em `velodesk-agent.json` a todo computador que tenha outra. Só o VeloDesk instalado a aceita; quem usa sem instalar recebe a nova ao baixar o link de novo. Sem o `.json`, ninguém recebe oferta.

**Experimente antes em poucos computadores:** assine com `-so 111-222-333,444-555-666` e coloque o par em `/opt/velodesk/agent/teste/`, com os mesmos nomes. Para liberar a todos, mova os dois para a pasta principal. Para parar de oferecer, apague só o `.json`.

### Instalar em um domínio, sem perguntas

Um script de inicialização de computador (Política de Grupo > Configuração do computador > Scripts) roda com a conta do sistema, e por isso o Windows não pergunta nada:

1. Gere no painel um link para a empresa e baixe o arquivo. Não o renomeie.
2. Coloque-o **na pasta de scripts da própria política**, dentro de `SYSVOL`/`NETLOGON`, onde só administradores do domínio gravam. **Nunca em um compartilhamento comum:** quem puder trocar o arquivo manda em todos os computadores.
3. Chame-o com `--install`. Repetir a cada início não reinstala nem troca o cadastro.
4. O link vale 7 dias. Quando todos estiverem no painel, tire o script da política.

## 7. Backup

Crie `/etc/cron.daily/velodesk-backup` com permissão `755`:

```bash
#!/bin/sh
set -e
umask 077
mkdir -p /opt/velodesk/backup
cd /opt/velodesk/backup
db=$(docker ps -q -f label=com.docker.compose.project=velodesk_app -f label=com.docker.compose.service=velodesk-postgres)
docker exec "$db" pg_dump -U velodesk -Fc velodesk > novo.tmp
mv novo.tmp "$(date +%F).dump"
find . -name '*.dump' -mtime +14 -delete
```

`velodesk_app` ali é `<projeto>_<serviço>` do EasyPanel. Copie os arquivos para fora da VPS.

Para restaurar em um banco novo, suba o serviço primeiro, porque ele cria o papel de mesmo nome, `velodesk_app`, no Postgres. Com `$db` definido como acima:

```bash
docker exec -i "$db" pg_restore -U velodesk -d velodesk --clean --if-exists --exit-on-error < ARQUIVO.dump
```

## 8. Recuperar o master

Quem esquece a senha pede outra a um gerente; o único gerente de uma empresa pede ao master. A do master só sai pelo servidor, com `$srv` definido por `srv=$(docker ps -q -f label=com.docker.compose.project=velodesk_app -f label=com.docker.compose.service=velodesk-signaling)`:

```bash
docker exec "$srv" /app/velodesk-server reset-master-password EMAIL_DO_MASTER
```

A senha provisória aparece uma vez no terminal e vale 72 horas. O login antigo dele para de valer na hora, mas o comando não alcança um atendimento já aberto. Se houver suspeita de invasão, reinicie o serviço em seguida: `docker restart "$srv"` encerra todos os atendimentos.

## 9. Atualizar e voltar atrás

Na versão com a página de Configurações, confira antes se há e-mails repetidos ou empresas com o mesmo nome (`$db` como no passo 7). As duas consultas têm de voltar vazias; se não, o servidor novo recusa a migração e não sobe:

```bash
docker exec "$db" psql -U velodesk -d velodesk -c "SELECT LOWER(email), COUNT(*) FROM users GROUP BY 1 HAVING COUNT(*) > 1" -c "SELECT tenant_id, LOWER(name), COUNT(*) FROM client_companies GROUP BY 1, 2 HAVING COUNT(*) > 1"
```

Quem já está no painel continua dentro, mas com a tela antiga: peça para recarregar a página. O Painel Master antigo ainda pede uma senha digitada, que o servidor novo ignora. Se voltar à versão anterior, os dados ficam, mas ela não conhece senha provisória nem corta quem for bloqueado: um bloqueado que já entrou continua até o login vencer. Depois de atualizar, faça um atendimento de verdade com um segundo técnico.

Rode o backup antes de cada deploy. O campo Branch do EasyPanel só aceita branch, não commit nem tag. Para voltar, crie uma a partir da versão anterior (`git push origin COMMIT:refs/heads/volta`), aponte o campo para ela e faça o deploy de novo.
