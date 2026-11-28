// Package conta e o caso de uso "autenticar o acesso permanente neste
// computador" (2.3.65.8 e 2.3.65.23): a senha definida pelo dono, o segundo
// fator TOTP opcional e o limite de tentativas com bloqueio local. A regra
// vive aqui, sem Windows e sem rede; o armazenamento e o relogio entram por
// interface (Armazem, Cofre, Relogio) e sao trocados nos testes.
package conta

import (
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/reipair/reipair-remoto/agente/permanente/dispositivo"
	"github.com/reipair/reipair-remoto/agente/permanente/senha"
	"github.com/reipair/reipair-remoto/agente/permanente/totp"
)

// Limites iguais aos do banco (`remoto.fn_registrar_senha_errada`): 5 erros
// bloqueiam por 15 minutos.
const (
	MaxFalhas     = 5
	TempoBloqueio = 15 * time.Minute
	janelaTOTP    = 1 // tolera 30 s de diferenca de relogio
)

// Estado e o que fica gravado no computador (arquivo restrito).
type Estado struct {
	Versao        int    `json:"versao"`
	DispositivoID string `json:"dispositivo_id"`
	SenhaHash     string `json:"senha_hash"`

	TOTPAtivo            bool   `json:"totp_ativo"`
	TOTPSegredoProtegido []byte `json:"totp_segredo_protegido,omitempty"` // pelo Cofre (DPAPI)
	TOTPUltimoPasso      int64  `json:"totp_ultimo_passo"`

	// O dono marcou no instalador que aceita o modo privacidade (tela preta).
	TelaPretaPermitida bool `json:"tela_preta_permitida"`

	Falhas       int       `json:"falhas"`
	BloqueadoAte time.Time `json:"bloqueado_ate"`
	CriadoEm     time.Time `json:"criado_em"`
}

// Armazem persiste o Estado.
type Armazem interface {
	Carregar() (*Estado, error) // ErrSemConta se ainda nao ha
	Salvar(*Estado) error
	Apagar() error
}

// Erros do caso de uso.
var (
	ErrSemConta    = errors.New("o acesso permanente ainda nao foi configurado neste computador")
	ErrJaExiste    = errors.New("ja existe uma senha do acesso permanente; revogue o acesso antes de configurar de novo")
	ErrSemTOTP     = errors.New("o segundo fator nao esta em configuracao")
	ErrCodigoTOTP  = errors.New("codigo do autenticador incorreto")
	ErrCredenciais = errors.New("senha ou codigo incorretos")
)

// ErroBloqueado: o dispositivo esta bloqueado localmente ate Ate.
type ErroBloqueado struct{ Ate time.Time }

func (e *ErroBloqueado) Error() string {
	return fmt.Sprintf("acesso bloqueado ate %s por tentativas erradas", e.Ate.Format("15:04:05"))
}

// ErroTentativa acompanha ErrCredenciais com o que o chamador precisa:
// quantas tentativas restam e se este erro acabou de bloquear. O servico usa
// isto para avisar o servidor (assinando antes, M10).
type ErroTentativa struct {
	Restantes int
	Bloqueou  bool
}

func (e *ErroTentativa) Error() string { return ErrCredenciais.Error() }
func (e *ErroTentativa) Unwrap() error { return ErrCredenciais }

// Opcoes escolhidas pelo dono no instalador.
type Opcoes struct {
	DispositivoID      string
	Senha              string
	ExigirTOTP         bool
	TelaPretaPermitida bool
}

// Autenticador reune as portas.
type Autenticador struct {
	Armazem Armazem
	Cofre   dispositivo.Cofre
	Agora   func() time.Time
	Params  senha.Parametros // padrao: senha.Padrao

	mu sync.Mutex
}

func (a *Autenticador) agora() time.Time {
	if a.Agora != nil {
		return a.Agora()
	}
	return time.Now()
}

func (a *Autenticador) params() senha.Parametros {
	if a.Params.MemoriaKiB == 0 {
		return senha.Padrao
	}
	return a.Params
}

// Configurar grava a senha do dono. Se ExigirTOTP, devolve o segredo em base32
// (para o QR code); o segundo fator so passa a valer depois de ConfirmarTOTP,
// que prova que o autenticador do dono ja le o codigo certo.
func (a *Autenticador) Configurar(o Opcoes) (segredoTOTP string, err error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if _, err := a.Armazem.Carregar(); err == nil {
		return "", ErrJaExiste
	} else if !errors.Is(err, ErrSemConta) {
		return "", err
	}
	if o.DispositivoID == "" {
		return "", errors.New("falta o id do dispositivo")
	}
	if err := senha.Validar(o.Senha); err != nil {
		return "", err
	}
	h, err := senha.Hash(o.Senha, a.params())
	if err != nil {
		return "", err
	}
	st := &Estado{Versao: 1, DispositivoID: o.DispositivoID, SenhaHash: h, TelaPretaPermitida: o.TelaPretaPermitida, CriadoEm: a.agora().UTC()}
	if o.ExigirTOTP {
		seg, txt, err := totp.NovoSegredo()
		if err != nil {
			return "", err
		}
		prot, err := a.Cofre.Proteger(seg)
		if err != nil {
			return "", fmt.Errorf("proteger o segredo TOTP: %w", err)
		}
		st.TOTPSegredoProtegido = prot
		segredoTOTP = txt
	}
	if err := a.Armazem.Salvar(st); err != nil {
		return "", err
	}
	return segredoTOTP, nil
}

// ConfirmarTOTP ativa o segundo fator com um codigo valido do autenticador.
func (a *Autenticador) ConfirmarTOTP(codigo string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	st, err := a.Armazem.Carregar()
	if err != nil {
		return err
	}
	if len(st.TOTPSegredoProtegido) == 0 {
		return ErrSemTOTP
	}
	seg, err := a.Cofre.Desproteger(st.TOTPSegredoProtegido)
	if err != nil {
		return err
	}
	passo, ok := totp.Verificar(seg, codigo, a.agora(), janelaTOTP, st.TOTPUltimoPasso)
	if !ok {
		return ErrCodigoTOTP
	}
	st.TOTPAtivo = true
	st.TOTPUltimoPasso = passo
	return a.Armazem.Salvar(st)
}

// Autenticar confere senha e, se ativo, o codigo TOTP. Regras:
//   - bloqueado: recusa sem calcular nada e sem aumentar o contador;
//   - cada tentativa e contada e gravada ANTES de conferir, para que matar o
//     processo no meio nao devolva tentativas;
//   - senha errada e codigo errado dao o mesmo erro (nao revela qual falhou) e
//     ambos contam;
//   - o codigo TOTP so vale uma vez (anti-replay).
func (a *Autenticador) Autenticar(senhaDigitada, codigo string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	st, err := a.Armazem.Carregar()
	if err != nil {
		return err
	}
	agora := a.agora()
	if agora.Before(st.BloqueadoAte) {
		return &ErroBloqueado{Ate: st.BloqueadoAte}
	}
	if !st.BloqueadoAte.IsZero() { // bloqueio acabou: recomeca a contagem
		st.Falhas = 0
		st.BloqueadoAte = time.Time{}
	}
	st.Falhas++ // pre-compromisso
	if err := a.Armazem.Salvar(st); err != nil {
		return fmt.Errorf("gravar a tentativa: %w", err)
	}

	okSenha, errConf := senha.Conferir(senhaDigitada, st.SenhaHash)
	if errConf != nil {
		return errConf // arquivo corrompido: nao e erro do dono, mas tambem nao libera
	}
	okTOTP := true
	var passo int64
	if st.TOTPAtivo {
		okTOTP = false
		if seg, err := a.Cofre.Desproteger(st.TOTPSegredoProtegido); err == nil {
			passo, okTOTP = totp.Verificar(seg, codigo, agora, janelaTOTP, st.TOTPUltimoPasso)
		}
	}
	if !okSenha || !okTOTP {
		restantes := MaxFalhas - st.Falhas
		bloqueou := false
		if st.Falhas >= MaxFalhas {
			st.BloqueadoAte = agora.Add(TempoBloqueio)
			restantes = 0
			bloqueou = true
		}
		if err := a.Armazem.Salvar(st); err != nil {
			return fmt.Errorf("gravar o bloqueio: %w", err)
		}
		return &ErroTentativa{Restantes: restantes, Bloqueou: bloqueou}
	}

	st.Falhas = 0
	st.BloqueadoAte = time.Time{}
	if st.TOTPAtivo {
		st.TOTPUltimoPasso = passo
	}
	if senha.PrecisaRehash(st.SenhaHash, a.params()) {
		if h, err := senha.Hash(senhaDigitada, a.params()); err == nil {
			st.SenhaHash = h
		}
	}
	return a.Armazem.Salvar(st)
}

// Info devolve o que a interface precisa saber sem expor segredo.
type Info struct {
	DispositivoID      string
	TOTPAtivo          bool
	TelaPretaPermitida bool
	BloqueadoAte       time.Time
}

// Info le o estado atual.
func (a *Autenticador) Info() (Info, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	st, err := a.Armazem.Carregar()
	if err != nil {
		return Info{}, err
	}
	return Info{DispositivoID: st.DispositivoID, TOTPAtivo: st.TOTPAtivo, TelaPretaPermitida: st.TelaPretaPermitida, BloqueadoAte: st.BloqueadoAte}, nil
}

// Revogar apaga a senha e o segundo fator deste computador (a chave do
// dispositivo e apagada por quem chama, junto).
func (a *Autenticador) Revogar() error {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.Armazem.Apagar()
}
