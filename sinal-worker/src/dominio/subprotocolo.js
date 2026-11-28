// A5: o ticket viaja no cabecalho Sec-WebSocket-Protocol (nunca na URL e nunca no corpo do pedido).
// O cliente oferece dois "subprotocolos": SUBPROTOCOLO e o proprio ticket (rr1.<payload>.<assinatura>, que so
// usa caracteres de token HTTP). O servidor escolhe SO o SUBPROTOCOLO na resposta, entao o ticket nao volta.
// DOMINIO PURO.

export const SUBPROTOCOLO = "reipair.v1";

/** Devolve o ticket do cabecalho ou null (cabecalho ausente, sem o subprotocolo, ou sem exatamente um ticket). */
export function ticketDoCabecalho(valor) {
  if (typeof valor !== "string" || valor.length > 1200) return null;
  const itens = valor.split(",").map((s) => s.trim()).filter(Boolean);
  if (!itens.includes(SUBPROTOCOLO)) return null;
  const tickets = itens.filter((i) => i.startsWith("rr1."));
  return tickets.length === 1 ? tickets[0] : null;
}
