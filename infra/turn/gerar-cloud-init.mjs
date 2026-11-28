// Gera cloud-init.yaml embutindo instalar-turn.sh (fonte unica). Uso: node gerar-cloud-init.mjs
import { readFileSync, writeFileSync } from "node:fs";

const script = readFileSync(new URL("./instalar-turn.sh", import.meta.url), "utf8").replace(/\r\n/g, "\n").trimEnd();
const indentar = (t) => t.split("\n").map((l) => (l ? "      " + l : l)).join("\n");

const yaml = `#cloud-config
# ReiPair Remoto: TURN (coturn) na VM Oracle Always Free. Secao 2.3.65.24.
# NAO coloque segredo aqui: o user-data pode ser lido pelo metadata da instancia. O segredo e gerado na VM.
# GERADO por gerar-cloud-init.mjs a partir de instalar-turn.sh. Edite SO as linhas DOMINIO e EMAIL_LE.
write_files:
  - path: /etc/reipair-turn/instalar.env
    permissions: "0600"
    content: |
      DOMINIO=turn.reipair.com.br
      EMAIL_LE=troque-por-um-email-seu@exemplo.com.br
  - path: /usr/local/sbin/instalar-turn.sh
    permissions: "0755"
    content: |
${indentar(script)}
runcmd:
  - [ bash, -c, "/usr/local/sbin/instalar-turn.sh > /var/log/reipair-turn-instalacao.log 2>&1" ]
`;
writeFileSync(new URL("./cloud-init.yaml", import.meta.url), yaml);
console.log("cloud-init.yaml gerado");
