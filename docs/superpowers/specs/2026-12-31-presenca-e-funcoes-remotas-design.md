# Quem está ligado, em tempo real, e as funções de acesso remoto

> 2026-12-31. **Aprovado pelo dono do produto em 2027-01-01.** O pedido é do dono do produto: ver quem está ligado e desligado em tempo real e ter as outras funções de acesso remoto. As decisões são propostas de uma reunião com dez papéis, conferidas no código, e valem depois da aprovação. Complementa o [desenho da atualização automática](2026-12-31-atualizacao-automatica-design.md).

## Por quê

Na segunda-feira às 8h o telefone toca. O técnico olha a lista e decide: ligado, pede o código; desligado, pede que a pessoa ligue o computador; não volta, manda alguém. Hoje a lista atrasa até 15 segundos, e mais de um minuto quando cai a energia. Também não diz que um colega já está atendendo.

Durante o atendimento, falta o que as outras ferramentas têm. A falta mais grave: quando o Windows pergunta "Deseja permitir que este aplicativo faça alterações?", o técnico para de conseguir clicar.

**Um defeito de hoje:** o envio de arquivos do painel é só uma tela. Ela mostra 100% e "verificado com sucesso", nada chega ao computador, e a auditoria grava `COMPLETED`. O chat também não chega ao cliente, e a conversa de um atendimento continua na tela do seguinte.

**Não pode acontecer:** o painel afirmar o que não sabe; a lista virar relógio de ponto dos funcionários dos clientes; uma função servir a quem aplica golpe; o técnico agir como administrador sem a pessoa ter clicado em "Sim".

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
| **"Pedir administrador" no atendimento (escolhido para clientes)** | Nada fica instalado; vale só naquele atendimento | Precisa de alguém na frente do computador |
| Serviço do Windows | Funciona sem ninguém e na tela de login | Pede administrador na instalação e fica com poder total. Só para os computadores da empresa, num desenho próprio |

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
12. **Pedir administrador.** O técnico clica, o Windows pergunta no computador e a pessoa responde "Sim". Um auxiliar com permissão de administrador passa a aplicar o mouse e o teclado do técnico, só até o fim do atendimento.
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

## Entregas

| | O que você ganha | Precisa de programa novo no PC? |
| :--- | :--- | :--- |
| **0. Prova do "Pedir administrador"** | Saber se funciona antes de construir. É descartável e precisa de alguém para clicar em "Sim" | Só no de teste |
| **1. Lista ao vivo, sem botões falsos** (1 a 4, 6, 7, 9, 10) | Quem está ligado, sem contato e em atendimento, por empresa | Não |
| **2. Atualização automática, com a despedida** (5, 15 e o outro desenho) | Desligado, suspenso ou programa fechado; versões novas chegam sozinhas | Sim, **o último download manual** |
| **3. Pronto para espalhar** (8 e o certificado) | Remover computador; programa assinado | Chega sozinho |
| **4. Digitar texto** (11) | Colar senhas, caminhos e comandos | Chega sozinho |
| **5. Pedir administrador** (12) | Instalar e atualizar programas | Chega sozinho |
| **6. Enviar arquivo** (13) | Mandar instaladores e documentos | Chega sozinho |
| **7. Reiniciar e voltar** (14) | Continuar depois de reiniciar | Chega sozinho |

**Nenhum computador de cliente antes das entregas 1, 2 e 3.** Depois da 7, um dia inteiro de uso real, anotando cada volta à ferramenta antiga. Essa lista ordena o que vem a seguir: segundo monitor, dados do computador, receber arquivo, chat.

O serviço para os computadores da empresa (acesso sem ninguém na frente, tela de login) terá desenho próprio. Um executável que roda com poder total não pode morar numa pasta que o usuário altera.

### O que a prova da entrega 0 precisa mostrar

1. O técnico clica e digita no Gerenciador de Tarefas e num instalador aberto como administrador.
2. A imagem volta sozinha depois da pergunta do Windows, sem derrubar o atendimento.
3. O auxiliar recusa outro programa e fecha junto com o atendimento.

Se a 1 ou a 2 falhar, a entrega 5 sai da fila e o serviço volta à mesa.

## Não fazer

- **Tela preta e bloqueio do mouse do cliente:** é o que o golpe do falso reembolso usa para esconder o que está fazendo.
- **Senha permanente em computador de cliente:** quebra a regra de que a pessoa autoriza cada acesso.
- **Senha de administrador pelo painel, ou pergunta do Windows sem a tela segura.**
- **Histórico de liga e desliga de cliente.**
- **Som, impressão remota, ligar pela rede, gravação e inventário,** enquanto nenhum cliente pedir. Ligar pela rede ainda exige outro computador ligado no mesmo local.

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

- **Outro programa do mesmo usuário pode alterar o VeloDesk,** que mora numa pasta dele, e pegar carona no auxiliar da decisão 12 depois do "Sim". Toda ferramenta instalada sem administrador tem esse limite. O auxiliar durar só o atendimento reduz a janela, não a fecha.
- **Se a conexão com o servidor cair, o atendimento termina** e é preciso outro código, como hoje. Será medido no dia de uso real.
- **"Ligado" quer dizer programa conectado.** Computador ligado na tela de login, ou com o VeloDesk fechado, não aparece como ligado.
- **O certificado custa de US$ 150 a 300 por ano** e depende de compra e validação da empresa pelo dono.
