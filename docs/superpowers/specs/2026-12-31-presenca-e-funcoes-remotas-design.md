# Quem está ligado, em tempo real, e as funções de acesso remoto

> 2026-12-31. **Aprovado pelo dono do produto em 2027-01-01.** O pedido é do dono do produto: ver quem está ligado e desligado em tempo real e ter as outras funções de acesso remoto. As decisões são propostas de uma reunião com dez papéis, conferidas no código, e valem depois da aprovação. Complementa o [desenho da atualização automática](2026-12-31-atualizacao-automatica-design.md).

## Por quê

Na segunda-feira às 8h o telefone toca. O técnico olha a lista e decide: ligado, pede o código; desligado, pede que a pessoa ligue o computador; não volta, manda alguém. Hoje a lista atrasa até 15 segundos, e mais de um minuto quando cai a energia. Também não diz que um colega já está atendendo.

Durante o atendimento, falta o que as outras ferramentas têm. A falta mais grave: quando o Windows pergunta "Deseja permitir que este aplicativo faça alterações?", o técnico para de conseguir clicar.

**Um defeito de hoje:** o envio de arquivos do painel é só uma tela. Ela mostra 100% e "verificado com sucesso", nada chega ao computador, e a auditoria grava `COMPLETED`. O chat também não chega ao cliente, e a conversa de um atendimento continua na tela do seguinte.

**Não pode acontecer:** o painel afirmar o que não sabe; a lista virar relógio de ponto dos funcionários dos clientes; uma função servir a quem aplica golpe; o técnico agir como administrador num computador em que ninguém respondeu "Sim" na instalação.

## Caminhos considerados

**Tempo real**

| Caminho | Liga, desliga, entra em atendimento | Queda de energia ou internet | Custo |
| :--- | :--- | :--- | :--- |
| Hoje | até 15 s | até 75 s | nenhum |
| Perguntar a cada 5 s | até 5 s | até 50 s | mínimo |
| **O servidor avisa "algo mudou" (escolhido)** | cerca de 1 s | 30 a 45 s | pequeno |

Na queda de energia ninguém se despede: só o silêncio revela. Baixar mais esse prazo faria um Wi-Fi ruim aparecer como computador desligado.

**Janelas de administrador**

| Caminho | A favor | Contra |
| :--- | :--- | :--- |
| "Pedir administrador" a cada atendimento | Nada fica instalado; vale só naquele atendimento | Precisa de alguém na frente do computador, e cada pergunta do Windows para a imagem |
| **Serviço do Windows (escolhido em 2027-01-01, decisão 18)** | O acesso já vem com administrador; funciona na tela de login, que é onde para um computador ligado pela rede | Pede administrador uma vez, na instalação, e fica com poder total sobre o computador |

## A tela

```
Computadores                      4 ligados de 6 · atualizado agora
[ Buscar computador, ID ou empresa                               ]

Clínica Vida                                        2 ligados de 3
  ●  RECEPCAO-01    Ligado                               [Conectar]
  ◉  CONSULTORIO-2  Em atendimento com Carlos
  ○  FINANCEIRO     Desligado ou reiniciando · hoje, 18:02

Padaria Sol                                         2 ligados de 3
  ●  CAIXA-01       Ligado                               [Conectar]
  ●  ESCRITORIO     Ligado                               [Conectar]
  ◌  CAIXA-02       Sem contato · há 3 min
```

## Decisões

### Quem está ligado

1. **Só dizer o que se sabe.** Cada estado tem cor, forma e texto:

   | Estado | Quando |
   | :--- | :--- |
   | ● Ligado | O programa está conectado agora |
   | ◉ Em atendimento com Carlos | Há sessão aprovada, e a conexão dela é a atual do computador |
   | ○ Desligado ou reiniciando, Suspenso, Saiu do Windows, Programa fechado | O programa se despediu e disse o motivo (exige a versão 1.1.0) |
   | ◌ Sem contato | A conexão sumiu sem despedida: energia, internet ou travamento |

2. **O servidor avisa na hora, sem contar o que mudou.** O painel abre uma conexão ao entrar e recebe só "algo mudou"; então busca a lista, e o servidor confere de novo o login, o papel e a carteira. Quem foi bloqueado não aprende nada pelo aviso. No máximo um aviso por segundo, para a volta de muitos computadores não virar enxurrada. A consulta de 15 segundos continua como reserva, e a fila de chamados usa o mesmo aviso.
3. **Prazo de queda de 45 segundos** (hoje 60), com ping a cada 15 e **qualquer mensagem renovando o prazo**. Hoje só a resposta ao ping renova, e o intervalo é calculado a partir do prazo: baixar só o prazo deixaria 4,5 segundos para a resposta.
4. **"Há 3 min" é contado pelo servidor.** O último contato dos conectados é gravado a cada 5 minutos; hoje, se o servidor cair, ele volta à hora em que o computador conectou.
5. **Despedida.** O agente 1.1.0 avisa o motivo antes de cair. O servidor fecha a conexão ao receber, guarda só o último motivo e o apaga quando o computador volta. Despedida de conexão já substituída é ignorada, senão a troca de versão pareceria queda. Regras do Windows [conferidas](https://learn.microsoft.com/windows/win32/shutdown/wm-endsession):
   - o aviso sai no `WM_ENDSESSION` confirmado, com até 2 segundos para enviar;
   - o Windows não distingue desligar de reiniciar, daí o texto; sair da conta ele distingue;
   - para a suspensão, o programa se inscreve com [`RegisterSuspendResumeNotification`](https://learn.microsoft.com/windows/win32/w8cookbook/desktop-activity-moderator), senão notebooks modernos não avisam.
6. **A lista não engana parada nem pula.** Se as consultas falharem, aparece "Sem atualização desde 14:32" e as cores se apagam. Ao voltar para a aba, ela se atualiza. A ordem é por empresa e nome e não muda com o estado; a página atual se mantém. No celular, cada computador vira um cartão com o botão largo.
7. **Sem histórico e sem alerta em computador de cliente.** Só "agora" e "último contato". Um registro de liga e desliga mostraria o horário de trabalho das pessoas.
8. **Remover computador** (gerente, ou master com liberação): apaga o cadastro, encerra na hora a conexão e o atendimento e registra na auditoria. Sessões e auditoria antigas ficam: nenhuma aponta para o cadastro.

### Tirar o que mente

9. **Saem do painel** Arquivos, Chat, Ctrl+Alt+Del e Win+L. Arquivos volta na entrega 6. Os outros três não têm data: Ctrl+Alt+Del e Win+L exigem o serviço, e o chat espera o uso real pedir, porque o atendimento já acontece por telefone.
10. **O servidor deixa de aceitar do navegador o resultado de um envio.** Os registros antigos ficam, porque a auditoria não se altera, e aparecem como "Envio não comprovado".

### Funções do atendimento

11. **Digitar texto.** O técnico cola numa caixa do painel e clica em "Digitar no computador". O texto chega como digitação, pelo mesmo caminho das teclas, e não passa pela área de transferência: uma senha não fica guardada no computador do cliente. A caixa avisa que cada quebra de linha equivale a Enter. A área de transferência **nunca** se sincroniza sozinha.
12. **Pedir administrador.** *(Substituída pela decisão 18; volta só se a prova falhar.)* O técnico clica, o Windows pergunta no computador e a pessoa responde "Sim". Um auxiliar com permissão de administrador passa a aplicar o mouse e o teclado do técnico, só até o fim do atendimento.
    - Cada nova pergunta do Windows continua com a pessoa. Nessa hora a imagem para, e o painel diz: "O Windows está perguntando algo no computador. Peça para a pessoa responder."
    - Conta sem administrador: quem tem a senha digita lá. **Nunca** pelo painel.
    - O auxiliar só aceita o processo que o abriu e morre com o atendimento.
    - Só é publicado com o certificado; sem ele, a pergunta diria "Editor desconhecido".
13. **Enviar arquivo de verdade,** do técnico para o computador, até 200 MB:
    - a pessoa aceita cada arquivo na janela do VeloDesk, com alerta se for programa; clique feito pelo técnico não vale;
    - vai para `Downloads\VeloDesk`, só com o nome final, sem sobrescrever nem abrir, com a marca "veio da internet"; envio interrompido é apagado;
    - só aparece como concluído depois que o agente confere o SHA-256 e informa o resultado **direto ao servidor**.
14. **Reiniciar e voltar.** A pessoa clica em "Reiniciar", sem forçar o fechamento de programas. Ao entrar de novo no Windows, a janela pergunta se o mesmo técnico pode continuar: um clique, sem código, válido por 10 minutos. Abre uma única vez pelo `RunOnce`, porque o início automático pode estar desligado.
15. **O painel só mostra a função que o programa daquele computador tem,** pela versão informada.
16. **Tela preta e bloqueio de teclado e mouse** (dono do produto, 2027-01-01: está previsto em contrato, e quem está na frente do computador às vezes atrapalha o técnico). São dois botões do atendimento, um para cada coisa. O resto desta decisão é proposta do desenho:
    - **Quem autoriza é o contrato, registrado uma vez.** Em Configurações, o gerente liga "Tela preta e bloqueio autorizados em contrato" por empresa-cliente e para os computadores internos. Nasce desligado; ligar e cada uso vão para a auditoria. O código da pessoa continua necessário para abrir o atendimento.
    - **A tela preta diz o que é:** "Atendimento em andamento com Carlos. A tela volta quando ele terminar." Cobre todos os monitores e não aparece para o técnico, pelo mesmo recurso que já esconde a moldura ([`WDA_EXCLUDEFROMCAPTURE`](https://learn.microsoft.com/windows/win32/api/winuser/nf-winuser-setwindowdisplayaffinity), Windows 10 de 2020 em diante). Em Windows mais antigo o botão não aparece: o técnico também veria preto.
    - **O bloqueio** descarta o que vem do teclado e do mouse de verdade e deixa passar o que o técnico envia ([`LLKHF_INJECTED`](https://learn.microsoft.com/windows/win32/api/winuser/ns-winuser-kbdllhookstruct)). Não pede administrador, mas não alcança janelas abertas como administrador antes da decisão 18.
    - **Nunca prende ninguém:** os dois acabam com o atendimento, com a queda da conexão, com o fechamento do programa e com Ctrl+Alt+Del, que o Windows não deixa bloquear.
17. **Ligar pela rede (Wake-on-LAN), obrigatório** (dono do produto, 2027-01-01). Botão "Ligar" em quem está desligado ou suspenso:
    - O agente informa o endereço físico da placa de rede com cabo e a rede em que está. O servidor escolhe outro computador **ligado, da mesma empresa-cliente e na mesma rede**, e é ele que envia o sinal. O painel diz quem enviou e avisa quando o computador aparecer, ou que não apareceu em 3 minutos.
    - **Sem nenhum outro computador ligado no local, não há quem envie.** A saída é o roteador: o MikroTik tem o comando pronto. Fica para quando um cliente de um computador só precisar.
    - **O Windows só garante acordar quem está suspenso ou hibernado** ([Microsoft](https://learn.microsoft.com/troubleshoot/windows-client/setup-upgrade-and-drivers/wake-on-lan-feature)). Desligado por completo depende da placa-mãe, com a opção ligada na BIOS e a Inicialização Rápida desligada. Por isso a entrega inclui uma verificação por computador ("pronto para ligar pela rede" e o que falta) e um teste de verdade na instalação: funcional é ter ligado uma vez, não ter o botão.
    - Por Wi-Fi não é prometido.
    - **Depende da decisão 18:** o computador acorda na tela de login, e ali só um serviço do Windows está conectado.
18. **O acesso já vem com administrador** (dono do produto, 2027-01-01). O como é proposta do desenho, e segue a decisão 4 de `docs/DECISOES.md`:
    - **Uma pergunta do Windows, na instalação.** Aberto pelo link, o programa pede administrador. Com o "Sim", ele se instala em `%ProgramFiles%\VeloDesk` como serviço do Windows. Com o "Não", ou numa conta sem administrador, roda de onde está, como hoje, sem se instalar.
    - **O serviço só vigia.** Ele mantém abertos, na tela em uso, dois processos. Um, com a conta do sistema, captura a tela e aplica mouse e teclado, inclusive nas perguntas do Windows e na tela de login. O outro, com a conta da pessoa, mostra a janela. *(Eram um só; a prova de 2027-01-01 mostrou que a página não abre na conta do sistema, e a Microsoft [não permite](https://learn.microsoft.com/troubleshoot/microsoft-edge/development/webview2-fails-as-system-user).)* O processo da janela não manda no outro: pede, e o pedido é conferido.
    - **O que não muda:** o código da pessoa em cada atendimento, a moldura, o aviso no topo, o botão de encerrar e a auditoria.
    - **Fica mais seguro num ponto:** a pasta do programa deixa de ser alterável por outro programa do mesmo usuário.
    - **Fica mais sério em outro:** uma falha no VeloDesk passa a valer o computador inteiro. Por isso a assinatura das versões e o certificado continuam obrigatórios antes do primeiro cliente.
    - **Em aberto, decisão do dono:** quem informa o código num computador ligado de longe, sem ninguém na frente. Hoje, ninguém entra.

## Entregas

| | O que você ganha | Precisa de programa novo no PC? |
| :--- | :--- | :--- |
| **0. Prova do acesso com administrador** (18) | Saber se funciona antes de construir. É descartável e precisa de alguém para clicar em "Sim" | Só no de teste |
| **1. Lista ao vivo, sem botões falsos** (1 a 4, 6, 7, 9, 10) | Quem está ligado, sem contato e em atendimento, por empresa | Não |
| **2. Atualização automática, com a despedida** (5, 15, 18 e o outro desenho) | Desligado, suspenso ou programa fechado; acesso com administrador; versões novas chegam sozinhas | Sim, **o último download manual** |
| **3. Pronto para espalhar** (8 e o certificado) | Remover computador; programa assinado | Chega sozinho |
| **3A. Ligar pela rede** (17) | Ligar de longe um computador suspenso ou desligado | Chega sozinho |
| **3B. Tela preta e bloqueio** (16) | Trabalhar sem ninguém mexer nem ver | Chega sozinho |
| **4. Digitar texto** (11) | Colar senhas, caminhos e comandos | Chega sozinho |
| **6. Enviar arquivo** (13) | Mandar instaladores e documentos | Chega sozinho |
| **7. Reiniciar e voltar** (14) | Continuar depois de reiniciar | Chega sozinho |

**Nenhum computador de cliente antes das entregas 1, 2 e 3.** Depois da 7, um dia inteiro de uso real, anotando cada volta à ferramenta antiga. Essa lista ordena o que vem a seguir: segundo monitor, dados do computador, receber arquivo, chat.

O acesso sem ninguém na frente terá desenho próprio. Um executável que roda com poder total não pode morar numa pasta que o usuário altera.

### O que a prova da entrega 0 precisa mostrar

> **Passou em 2027-01-01**, com a janela num processo à parte. A volta da imagem depois do desbloqueio fica para conferir na instalação de verdade. Resultado em [Task 7 do plano](../plans/2027-01-01-atualizacao-automatica.md).

1. Um processo com a conta do sistema, aberto pelo serviço na tela do usuário, mostra a janela e a página do VeloDesk.
2. Ele captura a pergunta do Windows e a tela bloqueada, e a imagem volta ao normal depois, sem reiniciar o processo.
3. O mouse e o teclado dele funcionam na pergunta do Windows e no Gerenciador de Tarefas.

Se a 2 ou a 3 falhar, a instalação fica por usuário, como estava aprovado, e vale a decisão 12. Se só a 1 falhar, a janela vai para um processo separado, com a conta da pessoa.

## Não fazer

- **Tela preta ou bloqueio escondidos:** sem aviso na própria tela, sem registro na auditoria ou em empresa que não autorizou. Com autorização, ver a decisão 16.
- **Senha permanente em computador de cliente:** quebra a regra de que a pessoa autoriza cada acesso.
- **Senha de administrador pelo painel, ou pergunta do Windows sem a tela segura.**
- **Histórico de liga e desliga de cliente.**
- **Som, impressão remota, gravação e inventário,** enquanto nenhum cliente pedir.

## O que muda na entrega 1

| Onde | O quê |
| :--- | :--- |
| `server/internal/signaling/client.go` | Prazo, ping e renovação por qualquer mensagem |
| `server/internal/signaling/hub.go`, `message.go` | Painéis que acompanham, aviso, "em atendimento", último contato a cada 5 min |
| `server/internal/api/devices.go` | Estado, nome do técnico, nome da empresa, há quanto tempo |
| `server/internal/api/sessions.go`, `schema.sql` | Fim do registro de envio pelo navegador e do padrão `COMPLETED` |
| `viewer/.../OfficeDashboard.tsx`, `DevicesView.tsx`, `api.ts` | Conexão de acompanhamento, lista por empresa, estados, faixa de lista parada |
| `viewer/src/components/FileTransferModal.tsx`, `ControlToolbar.tsx` e o chat | **Saem** a tela de envio, o chat e os dois atalhos |

## Como saber que funciona

Testes automáticos da entrega 1:
- Computador que conecta, cai ou entra em atendimento gera aviso; dez mudanças no mesmo segundo geram um.
- O aviso não traz nome, ID nem empresa. Usuário bloqueado com o painel aberto recebe recusa ao buscar a lista.
- Técnico só vê os computadores da carteira dele, também no estado "em atendimento".
- Silêncio de 45 segundos derruba; uma mensagem qualquer aos 40 mantém.
- Reconexão do mesmo computador não o mostra como caído, e a sessão da conexão antiga não o mostra em atendimento.
- O servidor recusa registro de envio vindo do navegador.

De ponta a ponta, com o agente de verdade e cronômetro: ligar, fechar, cortar a rede, reiniciar o servidor, atender com dois painéis abertos e desligar a internet do técnico.

Entregas 2 a 7: cada uma leva os testes no próprio plano.

## Riscos

- **O programa passa a ter poder total sobre o computador** (decisão 18). Quem conseguir publicar uma versão falsa controla todos eles; quem segura isso é a assinatura, com a chave fora do servidor.
- **Se a conexão com o servidor cair, o atendimento termina** e é preciso outro código, como hoje. Será medido no dia de uso real.
- **"Ligado" quer dizer programa conectado.** Com o VeloDesk fechado, o computador não aparece como ligado; na tela de login, só com o serviço da decisão 18.
- **O certificado custa de US$ 150 a 300 por ano** e depende de compra e validação da empresa pelo dono.
