// API FALSA so para o roteiro manual do acesso permanente (E5): imita a Edge
// Function publica do vinculo enquanto a real nao existe. NAO e seguranca, NAO vai
// para producao. Uso: node scripts/api-falsa-vinculo.mjs [porta]   (padrao 8788)
import http from "node:http";
import { createHash } from "node:crypto";

const porta = Number(process.argv[2] || 8788);
http
  .createServer((req, res) => {
    let corpo = "";
    req.on("data", (d) => (corpo += d));
    req.on("end", () => {
      res.setHeader("Content-Type", "application/json");
      if (req.method === "POST" && req.url === "/functions/v1/reipairsys-remoto-agente-convite") {
        res.end(JSON.stringify({ ok: true, loja_nome: "Loja de Teste (API falsa)", loja_cnpj: "00.000.000/0001-91", apelido: "PC de teste" }));
        return;
      }
      if (req.method === "POST" && req.url === "/functions/v1/reipairsys-remoto-agente-vinculo") {
        const p = JSON.parse(corpo || "{}");
        const impressao = createHash("sha256").update(String(p.chave_publica ?? "")).digest("hex");
        console.log("vinculo recebido:", { dispositivo: p.dispositivo, senha_definida: p.senha_definida, privacidade: p.privacidade_permitida_dono, chave: p.chave_publica });
        res.end(JSON.stringify({ ok: true, codigo_aprovacao: "123456", impressao_digital: impressao }));
        return;
      }
      res.statusCode = 404;
      res.end(JSON.stringify({ ok: false, erro: "nao_implementado_na_api_falsa" }));
    });
  })
  .listen(porta, "127.0.0.1", () => console.log(`API falsa em http://127.0.0.1:${porta}`));
