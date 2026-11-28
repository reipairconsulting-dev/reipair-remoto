# TURN do ReiPair Remoto (coturn na Oracle Cloud Always Free)

Seção 2.3.65.24 do documento mestre. **Nada aqui foi executado**: nenhuma conta, VM ou DNS foi criado. Custo zero: só recursos Always Free.

## Arquivos

| Arquivo | Para quê |
|---|---|
| `instalar-turn.sh` | Instala e endurece o coturn (fonte única). Idempotente. |
| `cloud-init.yaml` | Gerado por `node gerar-cloud-init.mjs` a partir do script. É o que se cola na criação da VM. |
| `credencial/turn-credencial.ts` | Emissão da credencial temporária (referência para a Edge do ticket). |
| `credencial/turn-credencial.test.ts` | 9 testes: `node --test infra/turn/credencial/turn-credencial.test.ts` (Node 22.18+ ou 24). |

## O que a Oracle oferece de graça (fonte: docs.oracle.com, Always Free Resources)

- Até 2 VMs `VM.Standard.E2.1.Micro` (1/8 OCPU, 1 GB, **até 50 Mbps pela internet**, 1 VNIC, 1 IP público).
- Ampere A1: 1.500 OCPU-horas e 9.000 GB-horas por mês (equivale a 2 OCPUs e 12 GB).
- **10 TB por mês de saída de dados** e 200 GB de disco somados (boot + blocos).
- A Oracle pode recuperar instância Always Free ociosa (7 dias com CPU, rede e, no A1, memória abaixo de 20% no percentil 95). Um TURN com pouco uso corre esse risco: ver "Ociosidade" abaixo.
- Ingress é negado por padrão; regras (Security List ou NSG) liberam por protocolo, porta e CIDR. A Oracle recomenda NSG. Regras com estado (padrão) liberam a resposta sozinhas. Tráfego para 169.254.0.0/16 não passa pelas regras. A imagem Ubuntu tem firewall do sistema próprio: precisa liberar nos dois lugares (o script cuida do segundo).

Observação 2.3.53.12: a região `sa-saopaulo-1` já teve falta de capacidade. Se a micro (AMD) der "Out of capacity", tente outro domínio de disponibilidade da mesma região; só em último caso a A1.

## Passo a passo para o Davi (painel da Oracle)

1. **Compute > Instances > Create instance.** Nome `reipair-turn`. Região: a mesma da VM atual (a conta tem região "casa"; Always Free só vale nela).
2. **Image and shape:** imagem **Canonical Ubuntu 22.04** (ou 24.04). Shape **VM.Standard.E2.1.Micro** (marcada "Always Free eligible"). Se faltar capacidade, outro Availability Domain.
3. **Networking:** VCN e sub-rede **pública**; marque **Assign a public IPv4 address**. Em "Network security groups" crie um NSG `nsg-reipair-turn` (passo 4).
4. **Regras de entrada (todas com origem `0.0.0.0/0`, com estado):**

   | Protocolo | Porta de destino | Motivo |
   |---|---|---|
   | UDP | 3478 | STUN/TURN |
   | TCP | 3478 | TURN em TCP |
   | TCP | 5349 | TURN sobre TLS (`turns:`) |
   | UDP | 49152-49999 | relays do TURN |
   | TCP | 80 | só o desafio do Let's Encrypt (pode fechar depois; reabra 80 só para renovar, ou deixe aberta: o certbot a usa a cada ~60 dias) |

   **Não abra a 22 para o mundo.** O SSH da VM existente é pelo cloudflared; faça igual (agente principal) ou use a "Cloud Shell/Console connection" da Oracle. Saída: deixe a regra padrão (todo tráfego).
5. **SSH keys:** gere o par pelo painel e guarde a chave privada fora do repositório.
6. **Boot volume:** 50 GB basta. **Show advanced options > Management > Cloud-init script:** cole o conteúdo inteiro de `cloud-init.yaml` **depois de trocar duas linhas**: `DOMINIO=turn.reipair.com.br` (confirme) e `EMAIL_LE=` (seu e-mail real). **Não coloque segredo no cloud-init** (o user-data é legível pelo metadata da VM).
7. **Create.** Anote o **IP público**. Para o IP não mudar, em Networking da instância use **Reserved public IP** (reservado em uso é gratuito na Oracle; confirme na tela) ou não pare/recrie a VM.
8. Peça ao agente principal o registro DNS (abaixo) **antes** do certificado: se a VM subir sem DNS, o certbot falha, o coturn sobe sem TLS e basta rodar `sudo /usr/local/sbin/instalar-turn.sh` de novo depois do DNS.

## Registro DNS (o agente principal cria pelo token da Cloudflare)

| Tipo | Nome | Conteúdo | Proxy |
|---|---|---|---|
| A | `turn` (turn.reipair.com.br) | IP público da VM | **DNS only (nuvem cinza)**. O proxy da Cloudflare não repassa UDP/TURN. |

TTL automático. Sem AAAA (a VM não tem IPv6 habilitado).

## Segredo da credencial

O instalador gera um segredo de 64 caracteres em `/etc/reipair-turn/segredo` (root e grupo turnserver) e o grava como `static-auth-secret`. Para levá-lo às Edge Functions e ao ReiPairSyS:

1. Pelo SSH (cloudflared): `sudo cat /etc/reipair-turn/segredo`.
2. Gravar como secret **`REMOTO_TURN_SECRET`** nas Edge Functions `reipairsys-remoto-ticket` e `reipairsys-remoto-agente-ticket`, e `REMOTO_TURN_DOMINIO=turn.reipair.com.br`. Não colar em chat, log ou commit.
3. Alternativa: criar o segredo antes, exportar `REMOTO_TURN_SECRET` e rodar o script (ele usa o valor e não gera outro).
4. Rotação: apague o arquivo, rode o script, atualize o secret nas Edges. Credenciais vivas morrem em até 10 minutos.

## Como a credencial funciona

REST API do coturn (`use-auth-secret`): usuário `expiração:sid`, senha `base64(HMAC-SHA1(segredo, usuário))`. A Edge só assina depois que o banco autorizou a sessão (`remoto.fn_emitir_ticket`). Validade padrão 600 s (60 a 3600). Integração: trecho comentado no fim de `turn-credencial.ts` (colocar em `supabase/functions/_shared/remoto-turn.ts`). O navegador e o agente recebem `iceServers` prontos e renovam pelo mesmo endpoint antes de `turn_expira_em`.

## Endurecimento aplicado pelo script

- Só UDP no relay, faixa 49152-49999, `no-tcp-relay`, `no-multicast-peers`.
- `denied-peer-ip` para 0/8, 10/8, 100.64/10, 127/8, **169.254/16 (inclui o metadata 169.254.169.254)**, 172.16/12, 192.168/16, faixas de teste e reservadas, e `::1`, `fc00::/7`, `fe80::/10`. Mais regra `iptables OUTPUT` por dono (usuário `turnserver`) bloqueando as mesmas redes privadas (defesa em profundidade; se o certbot ou DNS da VM falhar por isso, a regra vale só para o usuário do coturn, não para o root).
- `secure-stun`, `lt-cred-mech`, `fingerprint`, `stale-nonce=600`, sem painel CLI, sem DTLS.
- Limites (ajustáveis por variável no `instalar.env`): 5 MB/s no total (~40 Mbps, abaixo dos 50 da micro), 1 MB/s por alocação, 4 alocações por credencial, 100 no total.
- `unattended-upgrades` com reinício automático às 06:30 UTC (03:30 de Brasília); swap de 1 GB.
- Firewall do sistema: `iptables -I INPUT` antes das regras da imagem Oracle e `netfilter-persistent save` (a imagem termina em REJECT e só abre a 22).
- TLS: certbot standalone (HTTP-01) e hook de renovação que copia o certificado para `/etc/coturn/certs` e reinicia o coturn.

### LGPD e logs

O coturn não tem opção documentada para mascarar IP no log (conferido no `README.turnserver`). O que o script faz: log só em arquivo próprio, sem modo verbose, rotação diária e **retenção de 7 dias** (`RETENCAO_LOG_DIAS`). O `sid` do usuário liga a linha à sessão do banco, sem dado pessoal. **A CONFIRMAR com o jurídico:** prazo de guarda e se a política de privacidade do Remoto precisa citar o IP no log do relay.

## Como validar

1. **Portas:** de fora da VM, `nc -vzu turn.reipair.com.br 3478` (UDP é só indicativo) e `openssl s_client -connect turn.reipair.com.br:5349` (deve mostrar o certificado do Let's Encrypt).
2. **Credencial de teste** (num PC com Node, o segredo na variável de ambiente, nunca na linha de comando):
   `node -e "import('./infra/turn/credencial/turn-credencial.ts').then(async m=>{const c=await m.emitirCredencialTurn(process.env.REMOTO_TURN_SECRET,'teste-validacao-01',{dominio:'turn.reipair.com.br'});console.log(c.username);console.log(c.credential)})"`
3. **Trickle ICE** (https://webrtc.github.io/samples/src/content/peerconnection/trickle-ice/): remova os servidores padrão, adicione `turn:turn.reipair.com.br:3478` e depois `turns:turn.reipair.com.br:5349` com o usuário e a senha do passo 2, clique em "Gather candidates". Sucesso = aparece candidato do tipo **relay**. Sem credencial (ou vencida) tem de falhar com 401.
4. **turnutils_uclient** (vem com o pacote coturn, num PC Linux ou na própria VM): `turnutils_uclient -u USUARIO -w SENHA -p 3478 turn.reipair.com.br` (sem `-y` o teste é só cliente-servidor; veja `-h`).
5. **Prova de bloqueio:** peça uma alocação com peer `169.254.169.254` ou `10.0.0.1` (`turnutils_uclient ... -e 169.254.169.254`): tem de ser recusada (403 Forbidden IP).
6. Na VM: `sudo systemctl status coturn`, `sudo tail /var/log/coturn/turn.log`, `sudo cat /var/log/reipair-turn-instalacao.log`.

## Ociosidade (recuperação da Oracle)

Com pouco tráfego a VM pode ser considerada ociosa (limiar de 20% em CPU e rede por 7 dias). A VM do WhatsApp já ensinou isso (2.3.53.6). Mitigação de custo zero a decidir com o Davi: converter a conta para Pay As You Go sem gastar nada (a Oracle não recupera instâncias de contas pagas; **é decisão do Davi**, envolve cartão e não foi feito) ou monitorar e recriar a VM a partir do `cloud-init.yaml` (leva minutos; o DNS fica igual se o IP for reservado).

## Pendências A CONFIRMAR

- Se `no-cli` e `no-dtls` são aceitos pela versão do coturn do Ubuntu escolhido: rodar `turnserver -c /etc/coturn/turnserver.conf` e ler o `journalctl -u coturn`; ajustar o script se reclamar.
- Se o certbot em modo standalone consegue renovar com a porta 80 liberada (teste: `sudo certbot renew --dry-run`).
- Sintaxe de faixa IPv6 em `denied-peer-ip` na versão instalada.
- Licença do coturn: `LICENSE` do GitHub tem texto BSD de 3 cláusulas (Citrix Systems, 2011-2013), a API do GitHub o marca "NOASSERTION". Pacote Ubuntu: conferir `/usr/share/doc/coturn/copyright`.
