# Conexão permanente e atualização automática do agente

> 2026-12-31. **Aprovado pelo dono do produto em 2027-01-01.** As decisões 1 e 2 são do dono do produto. As demais são propostas deste desenho e valem depois da aprovação dele. Ajustado depois da reunião sobre [presença e funções remotas](2026-12-31-presenca-e-funcoes-remotas-design.md), da qual esta é a entrega 2. "**Provado**" marca o que foi testado neste Windows 11 antes de escrever.
>
> **Mudou em 2027-01-01:** o dono do produto quer que o acesso já venha com administrador ([decisão 18](2026-12-31-presenca-e-funcoes-remotas-design.md)). A prova passou no mesmo dia: a instalação é em `%ProgramFiles%\VeloDesk`, com um serviço do Windows, e isso substitui as decisões 3, 4, 5 e 9 e o modo de trocar de versão da 18. As demais continuam valendo.

## Por quê

Hoje cada versão nova obriga alguém a baixar o programa de novo em cada computador. Fechar a janela encerra o programa, ele não abre com o Windows e toda versão se chama "1.0.0", então ninguém sabe quem está desatualizado.

Queremos publicar uma vez e ver os computadores se atualizarem, sem atrapalhar um atendimento e sem abrir uma porta para quem invadir o servidor.

**Não pode acontecer:** computador ficar sem o programa por causa de uma atualização ruim; atendimento cortado por uma atualização; programa instalado sem que o cliente saiba ou consiga retirar; servidor invadido instalando programa nos clientes.

## Caminhos considerados

| Caminho | A favor | Contra |
| :--- | :--- | :--- |
| **O próprio programa se atualiza, por usuário (escolhido)** | Não pede administrador; usa a conexão que já existe; nenhuma dependência nova | Só fica conectado com o usuário logado no Windows |
| Serviço do Windows | Funciona antes do login e resiste a quedas | Pede administrador em cada cliente. É o caminho dos computadores da empresa, numa fatia própria |
| Loja ou instalador da Microsoft | A Microsoft cuida da atualização | Exige assinatura paga e publicação a cada versão, e tira o controle do servidor próprio |

## Decisões

### Ficar no computador

1. **Atualização automática** pela conexão permanente (dono do produto).
2. **Abre com o Windows em todos os computadores**, de empresas-clientes e internos (dono do produto).
3. **Instalação por usuário, sem administrador.** O programa baixado pelo link (`velodesk-<token>.exe`) grava uma cópia em `%LOCALAPPDATA%\Programs\VeloDesk\velodesk.exe`, abre essa cópia com o token e sai. Identidade e página continuam em `%LOCALAPPDATA%\VeloDesk`. A cópia grava os bytes, em vez de usar a cópia do Windows: esta leva junto a marca "veio da internet", que faria o Windows perguntar de novo a cada login (**provado**). A pessoa já respondeu a essa pergunta ao abrir o arquivo.
4. **Só o arquivo do link se instala.** Aberto com qualquer outro nome ou com opções na linha de comando, o programa roda onde está, como hoje. Se a cópia for barrada pela política da empresa, ele também roda onde está.
5. **Início:** valor `VeloDesk` em `HKCU\Software\Microsoft\Windows\CurrentVersion\Run`, com `--tray`. Quem o desligar no Gerenciador de Tarefas continua com ele desligado: o valor só é escrito na instalação e quando a pessoa marca a opção.
6. **O cliente sabe e manda:**
   - Na primeira abertura, a janela diz: "O VeloDesk fica neste computador e abre com o Windows. A <empresa de suporte> vê se ele está ligado agora e quando foi o último contato, mas só entra com o seu código. Para retirar: Configurações do Windows > Aplicativos." O nome da empresa vem num campo novo da resposta ao registro.
   - Ícone sempre visível ao lado do relógio, com **Abrir**, **Abrir com o Windows** (liga e desliga) e **Sair**.
   - Atalho no Menu Iniciar e entrada em Aplicativos instalados, com desinstalação que apaga programa, identidade, atalho e início automático.
7. **Fechar a janela** cancela o código ou encerra o atendimento, como hoje, e a esconde. Na primeira vez, um balão avisa que o programa continua ao lado do relógio. **Sair** encerra até o próximo login.
8. **Escondido, ele quase não pesa.** A página embutida (WebView2) e o relógio de 250 ms só existem com a janela aberta; hoje existem o tempo todo. Continua existindo uma janela nativa escondida, que recebe do Windows os avisos de desligar e suspender.
9. **Um por usuário do Windows.** Abrir de novo traz a janela que já existe. Um link novo troca o cadastro, menos durante um atendimento: aí o programa baixado só mostra a janela existente e sai. Um link antigo nunca põe uma versão mais velha no lugar da atual.
10. **O programa deixa de ser de console** (`windows_subsystem`), senão uma janela preta piscaria a cada login. As opções de linha de comando continuam escrevendo quando a saída é redirecionada ou quando ele é aberto de um terminal.

### Atualizar

11. **Versão de verdade.** O número sai de `agent/Cargo.toml` e vai no registro, que já tem o campo. Esta entrega é a `1.1.0`.
12. **O que é publicado:** `velodesk-agent.exe` e `velodesk-agent.json`, este com `version`, `sha256` e `signature`.
13. **Assinatura Ed25519** sobre `velodesk-agent\n<versão>\n<sha256>`. A chave pública fica no código do agente; a particular, só no PC do dono, em `%USERPROFILE%\.velodesk\agente.key`, nunca na VPS nem no repositório. Assina uma ferramenta pequena em Go (`server/cmd/assinar-agente`), sem dependência nova; o agente confere com a `ring`, que já está no executável (**provado**: aceita a assinatura do Go e recusa outra versão).
14. **A ferramenta pergunta a versão ao próprio executável** (`--version`). Um número digitado errado faria os computadores se atualizarem sem parar.
15. **Oferta:** ao registrar e a cada batida da conexão (15 segundos), o servidor compara a versão do agente com a publicada e, se forem diferentes, manda `update_available`. Quem decide é o agente: só aceita versão **maior** que a dele e com assinatura válida. Agentes que não conhecem a mensagem a ignoram, como já fazem hoje.
16. **Download numa segunda conexão WebSocket** (`/ws/agent-update`), com a mesma credencial do terminal, em blocos de 64 KB. Mantém a decisão 2 de `docs/DECISOES.md`: o agente não precisa de cliente HTTP. Sem fila de downloads: ela entra quando houver dezenas de computadores.
17. **Hora de trocar:** sem atendimento, sem código na tela, sem pedido de suporte sendo enviado e com a janela fora de uso (escondida ou atrás de outra). Enquanto isso não acontece, o arquivo conferido espera.
18. **A versão nova só ocupa o lugar depois de provar que conecta:**
    1. O agente atual grava `velodesk-novo.exe` e o abre em modo de sucessor. Por alguns segundos, "Permitir acesso" fica desligado, com "Atualizando, só um instante".
    2. O sucessor conecta com a mesma credencial. O servidor já deixa a conexão mais nova assumir. Registrado, ele avisa o atual, dizendo a própria versão.
    3. O atual confere se é a versão oferecida e sai. O sucessor troca de nome para `velodesk.exe` e mostra o ícone (**provado**: um programa em execução pode tomar o nome do antigo assim que este fecha).
    4. Se o sucessor cair, disser outra versão ou não conectar em 2 minutos, o atual o encerra, reconecta e só tenta de novo depois de 6 horas ou no próximo login.

    Até o passo 3, `velodesk.exe` é a versão que funcionava. Se a energia cair no meio, é ela que abre no próximo login.
19. **Teste antes de todos.** Os dois arquivos vão primeiro para a subpasta `teste/`, onde o `.json` leva também `only`, a lista de IDs que a recebem. Liberar é mover o par para a pasta principal. Os links de cadastro entregam sempre a versão principal.
20. **Voltar atrás é publicar o código anterior com número maior.** O agente nunca aceita número menor, senão quem invadisse o servidor poderia reinstalar uma versão antiga com falha conhecida.
21. **No painel,** cada computador mostra "VeloDesk 1.1.0" ao lado do ID. O servidor guarda o que o agente informou (`devices.agent_version`, até 32 caracteres, só números e pontos).
22. **Volta de uma queda do servidor sem atropelo:** a espera entre tentativas ganha um sorteio, para os computadores não voltarem todos no mesmo segundo. O máximo continua em 30 segundos. O agente também reconecta quando passa 45 segundos sem receber nada.
23. **Despedida:** antes de cair, o agente diz se o Windows vai desligar, suspender, sair da conta ou se o programa foi fechado. As regras estão na decisão 5 do outro desenho.
24. **Computador removido do painel.** Hoje o servidor responde "não autorizado" (401) a qualquer erro, até a uma pane do banco. Passa a ser 401 só para credencial inexistente ou errada; o resto é 503. No 401, o agente mostra "Este computador não está mais cadastrado", oferece a desinstalação e tenta de novo de hora em hora.
25. **O vídeo não depende do multicast da rede.** A biblioteca de vídeo procura nomes `.local` por multicast (mDNS) e, se a rede recusar, o atendimento inteiro falha com "O computador do cliente não conseguiu transmitir a tela" (**visto em 2027-01-01** no PC de desenvolvimento, erro 10065: o Windows escolheu para o multicast um adaptador de rede desconectado, que tinha prioridade sobre o que estava em uso). O agente desliga essa procura (`MulticastDnsMode::Disabled`). Falta provar que o vídeo continua indo direto entre computadores da mesma rede.

## O que muda

| Onde | O quê |
| :--- | :--- |
| `agent/src/install.rs` (novo) | Copiar, registrar início, atalho e desinstalação; retirar |
| `agent/src/update.rs` (novo) | Conferir a oferta, baixar, abrir o sucessor, trocar o nome |
| `agent/src/privacy/window.rs`, `webview.rs`, `window.html` | Esconder em vez de encerrar, ícone e menu, aviso da primeira vez, página só com a janela aberta |
| `agent/src/privacy/consent.rs` | Estado "atualizando", que recusa abrir acesso |
| `agent/src/signaling/client.rs`, `main.rs`, `cli.rs` | Oferta, sucessor, uma instância só, `--version`, `--tray`, sorteio na espera |
| `agent/src/helpdesk/tray.rs` | **Sai:** nunca mostrou ícone nenhum |
| `server/internal/signaling`, `handler/websocket.go` | Ler o `.json`, ofertar, `/ws/agent-update` |
| `server/internal/database` | Coluna `agent_version`, nos dois armazenamentos |
| `server/cmd/assinar-agente` (novo) | Criar a chave e assinar |
| `viewer/.../DevicesView.tsx`, `api.ts` | Mostrar a versão |
| `infra/README.md`, `docs/DECISOES.md` | Roteiro de publicação e decisão 22 |

## Como saber que funciona

Testes automáticos:
- Oferta recusada quando: versão igual ou menor, assinatura errada, `sha256` diferente do arquivo, `.json` ausente ou quebrado.
- Troca adiada com código na tela, atendimento, pedido sendo enviado ou janela em uso.
- Sucessor que cai, que mente a versão ou que não conecta: o atual continua atendendo.
- `teste/` só chega aos IDs da lista; terminal sem credencial não baixa.
- Banco fora do ar responde 503, e o agente não oferece a desinstalação; credencial removida responde 401, e ele oferece.
- Queda de energia simulada em cada passo da troca: `velodesk.exe` sempre abre e conecta.

De ponta a ponta, com o agente de verdade:
- `1.1.0` vai para uma `1.1.1` de teste e desta para uma `1.1.2`. **Nenhuma versão é liberada para todos sem provar que consegue se atualizar de novo.**
- Instalar pelo link, reiniciar, conferir o ícone, desligar o início automático, desinstalar e ver que nada sobrou.
- Memória e processador do agente escondido, comparados com hoje.

A instalação precisa ser testada fora do aplicativo do Claude, que enxerga uma cópia própria do registro e de `%LOCALAPPDATA%`: numa máquina virtual ou pelo terminal do usuário.

## Riscos

- **Programa sem assinatura paga.** Um programa que se copia, abre com o Windows e baixa outro se parece com vírus para um antivírus. No Windows 11, o Controle Inteligente de Aplicativos, quando ligado, [bloqueia executáveis sem assinatura e sem reputação](https://learn.microsoft.com/windows/apps/package-and-deploy/smartscreen-reputation), inclusive a atualização; nesse caso a versão antiga continua funcionando. O remédio é um certificado OV, de [US$ 150 a 300 por ano](https://learn.microsoft.com/windows/apps/package-and-deploy/code-signing-options). O serviço mais barato da Microsoft não atende o Brasil. Não impede esta entrega, mas é **condição para instalar no primeiro cliente**.
- **Perder a chave particular** acaba com a atualização automática: todos teriam de baixar o programa de novo. Guarde uma cópia fora do PC. **Se ela vazar**, quem também controlar o servidor instala o que quiser.
- **Versão que conecta mas tem outro defeito** passa pela prova da decisão 18. Quem segura isso é o teste em um computador e a decisão 20.
- **Se o programa travar e fechar sozinho,** só volta no próximo login. O serviço do Windows resolve isso nos computadores da empresa.

## Fora desta entrega

Serviço do Windows e acesso antes do login; botão de liberar versão no Painel Master (hoje é mover dois arquivos na VPS); baixar só a diferença entre versões; atualizar a `1.0.0`, que não sabe se atualizar e só está no computador do dono; fila de downloads e teste com 500 conexões, até haver dezenas de computadores. Remover computador do painel é a entrega 3 do outro desenho.
