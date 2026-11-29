// Codigo GERADO por scripts/gerar-chave-servidor. So a chave PUBLICA do servidor fica aqui (fixa no binario);
// a privada vive so no segredo REMOTO_SERVIDOR_CHAVE_PRIVADA das Edge Functions.
package servidor

// KidAtual e a chave que o servidor usa para assinar hoje.
const KidAtual = "s1"

// Publicas: kid -> chave publica Ed25519 (base64url sem preenchimento). Para trocar a chave, acrescente a nova
// ANTES de o servidor passar a assinar com ela (o binario leva a atual e a proxima).
var Publicas = map[string]string{
	"s1": "PTfgsrpfvseuGhz-tDQvc2kMNqW3D60sQZpvAY1GLYI",
}
