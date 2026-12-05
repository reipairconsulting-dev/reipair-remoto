package main

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/reipair/reipair-remoto/agente/permanente/conta"
	"github.com/reipair/reipair-remoto/agente/permanente/dispositivo"
)

// Acesso SEM SUPERVISAO no modo portatil (2.3.65.25.8, itens 1 a 5 e 7): o dono cria uma senha NESTE computador; lojas que ele ja aceitou e marcou como
// autorizadas podem entrar enquanto o programa estiver aberto, sem janela Aceitar e sem a segunda pergunta de mouse e teclado. A senha nunca sai daqui:
// so o hash Argon2id fica no disco, cifrado pela DPAPI do usuario (dispositivo.ArquivosProtegidos), e quem a confere e este processo.

var (
	errSenhasDiferentes = errors.New("as duas senhas não são iguais")
	errSemSenha         = errors.New("crie primeiro a senha do acesso sem supervisão")
)

// lojaAutorizada: a loja foi aceita neste computador e o dono marcou "Permitir que esta loja acesse sem supervisão".
type lojaAutorizada struct {
	Loja   string `json:"loja"`   // nome conferido pelo servidor (assinado no pedido)
	Ref    string `json:"ref"`    // identificador que o servidor devolveu no aceite; so serve para "tirar a loja" (acao assinada)
	Quando int64  `json:"quando"` // segundos Unix da autorizacao
}

type dadosSemSup struct {
	Versao         int              `json:"versao"`
	Lojas          []lojaAutorizada `json:"lojas"`
	InicioPorSenha bool             `json:"inicio_por_senha"` // a entrada "iniciar com o Windows" foi ligada junto com a senha (sai junto com ela)
}

// InicioAutomatico liga e desliga "Iniciar o ReiPair Remoto junto com o Windows" (no Windows: HKCU\...\Run, sem administrador).
type InicioAutomatico interface {
	Ligado() bool
	Ligar() error
	Desligar() error
}

// SemSupervisao e o estado local do acesso sem supervisao.
type SemSupervisao struct {
	Auth   *conta.Autenticador
	Arq    dispositivo.Arquivos
	Pasta  string
	Inicio InicioAutomatico
	Agora  func() time.Time

	mu sync.Mutex
}

// novaSemSupervisao monta o estado local com a senha e a lista protegidas pelo cofre dado (producao: DPAPI do usuario).
func novaSemSupervisao(pasta string, cofre dispositivo.Cofre, inicio InicioAutomatico) *SemSupervisao {
	arq := dispositivo.ArquivosProtegidos{Cofre: cofre}
	return &SemSupervisao{
		Auth:   &conta.Autenticador{Armazem: &conta.ArmazemArquivo{Caminho: filepath.Join(pasta, "senha.dat"), Arq: arq}, Cofre: cofre},
		Arq:    arq,
		Pasta:  pasta,
		Inicio: inicio,
	}
}

func (s *SemSupervisao) arquivoLojas() string { return filepath.Join(s.Pasta, "semsup.dat") }

func (s *SemSupervisao) agora() time.Time {
	if s.Agora != nil {
		return s.Agora()
	}
	return time.Now()
}

// lerDados le a lista. Arquivo ausente, de outro usuario ou editado vira "vazio" (falha fechada: nenhuma loja autorizada).
func (s *SemSupervisao) lerDados() dadosSemSup {
	b, err := s.Arq.Ler(s.arquivoLojas())
	if err != nil {
		return dadosSemSup{Versao: 1}
	}
	var d dadosSemSup
	if json.Unmarshal(b, &d) != nil || d.Versao != 1 {
		return dadosSemSup{Versao: 1}
	}
	var ok []lojaAutorizada
	for _, l := range d.Lojas {
		l.Loja = limparTexto(l.Loja)
		if l.Loja != "" && len(ok) < 50 {
			ok = append(ok, l)
		}
	}
	d.Lojas = ok
	return d
}

func (s *SemSupervisao) gravarDados(d dadosSemSup) error {
	d.Versao = 1
	b, err := json.Marshal(d)
	if err != nil {
		return err
	}
	return s.Arq.Gravar(s.arquivoLojas(), b)
}

// TemSenha diz se o dono ja criou a senha neste computador.
func (s *SemSupervisao) TemSenha() bool {
	_, err := s.Auth.Info()
	return err == nil
}

// TOTPAtivo diz se o segundo fator esta ativo (hoje so por configuracao futura; o protocolo ja o carrega).
func (s *SemSupervisao) TOTPAtivo() bool {
	i, err := s.Auth.Info()
	return err == nil && i.TOTPAtivo
}

// BloqueadoAte devolve ate quando o computador esta bloqueado por senhas erradas (zero = livre).
func (s *SemSupervisao) BloqueadoAte() time.Time {
	i, err := s.Auth.Info()
	if err != nil || !s.agora().Before(i.BloqueadoAte) {
		return time.Time{}
	}
	return i.BloqueadoAte
}

// Verificar confere senha (e codigo, se houver segundo fator). 5 erros bloqueiam por 15 minutos (conta.Autenticar); o bloqueio fica gravado e
// sobrevive a fechar e abrir o programa.
func (s *SemSupervisao) Verificar(senha, totp string) error { return s.Auth.Autenticar(senha, totp) }

// Criar grava a senha (regra forte de senha.Validar, duas digitacoes iguais) e, se pedido, liga o inicio com o Windows. Devolve um aviso (texto
// para o dono) se so o inicio automatico falhou; a senha vale mesmo assim.
func (s *SemSupervisao) Criar(computadorID, senha, confirmacao string, iniciarComWindows bool) (aviso string, err error) {
	if senha != confirmacao {
		return "", errSenhasDiferentes
	}
	if _, err := s.Auth.Configurar(conta.Opcoes{DispositivoID: computadorID, Senha: senha}); err != nil {
		return "", err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	d := dadosSemSup{Versao: 1}
	if iniciarComWindows && s.Inicio != nil {
		if e := s.Inicio.Ligar(); e != nil {
			aviso = "A senha foi criada, mas não foi possível ligar o início junto com o Windows."
		} else {
			d.InicioPorSenha = true
		}
	}
	if e := s.gravarDados(d); e != nil {
		_ = s.Auth.Revogar()
		if d.InicioPorSenha {
			_ = s.Inicio.Desligar()
		}
		return "", e
	}
	return aviso, nil
}

// Remover apaga a senha, a lista de lojas autorizadas e o inicio automatico que foi ligado junto com a senha.
func (s *SemSupervisao) Remover() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	d := s.lerDados()
	if err := s.Auth.Revogar(); err != nil {
		return err
	}
	_ = s.Arq.Remover(s.arquivoLojas())
	if d.InicioPorSenha && s.Inicio != nil {
		_ = s.Inicio.Desligar()
	}
	return nil
}

// Lojas devolve as lojas autorizadas (so existem enquanto ha senha).
func (s *SemSupervisao) Lojas() []lojaAutorizada {
	if !s.TemSenha() {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.lerDados().Lojas
}

// Autorizada diz se a loja de identificador lojaID (uuid assinado pelo servidor no pedido) foi autorizada a entrar sem supervisao E se ha senha. A
// comparacao e pelo identificador, nao pelo nome (o nome pode ser trocado ou repetido); entrada sem identificador nunca autoriza (falha fechada).
func (s *SemSupervisao) Autorizada(lojaID string) bool {
	lojaID = strings.ToLower(strings.TrimSpace(lojaID))
	if !refValida(lojaID) {
		return false
	}
	for _, l := range s.Lojas() {
		if l.Ref == lojaID {
			return true
		}
	}
	return false
}

var reRefLoja = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

func refValida(ref string) bool { return reRefLoja.MatchString(ref) }

// Autorizar guarda a loja (nome e identificador) na lista local depois de o servidor confirmar o aceite assinado. Sem identificador valido nao grava.
func (s *SemSupervisao) Autorizar(loja, ref string) {
	loja = limparTexto(loja)
	ref = strings.ToLower(strings.TrimSpace(ref))
	if loja == "" || !refValida(ref) || !s.TemSenha() {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	d := s.lerDados()
	var nova []lojaAutorizada
	for _, l := range d.Lojas {
		if l.Ref != ref {
			nova = append(nova, l)
		}
	}
	d.Lojas = append(nova, lojaAutorizada{Loja: loja, Ref: ref, Quando: s.agora().Unix()})
	_ = s.gravarDados(d)
}

// Tirar remove a loja da lista local e devolve o identificador dela para o aviso ao servidor (acao assinada).
func (s *SemSupervisao) Tirar(loja string) (ref string, achou bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	d := s.lerDados()
	var nova []lojaAutorizada
	for _, l := range d.Lojas {
		if l.Loja == loja {
			ref, achou = l.Ref, true
			continue
		}
		nova = append(nova, l)
	}
	if achou {
		d.Lojas = nova
		_ = s.gravarDados(d)
	}
	return ref, achou
}

// InicioLigado diz se "Iniciar junto com o Windows" esta ligado.
func (s *SemSupervisao) InicioLigado() bool { return s.Inicio != nil && s.Inicio.Ligado() }

// DefinirInicio liga ou desliga o inicio junto com o Windows (a caixa da janela). Depois de uma escolha explicita do dono, o inicio deixa de ser "por senha":
// remover a senha nao o desliga mais (so o desmarcar).
func (s *SemSupervisao) DefinirInicio(ligar bool) error {
	if s.Inicio == nil {
		return errors.New("início automático indisponível")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	var err error
	if ligar {
		err = s.Inicio.Ligar()
	} else {
		err = s.Inicio.Desligar()
	}
	if err != nil {
		return err
	}
	if s.TemSenha() {
		d := s.lerDados()
		d.InicioPorSenha = false
		_ = s.gravarDados(d)
	}
	return nil
}

// linhaInicio e o comando gravado em HKCU\...\Run: caminho entre aspas (pode ter espacos) e -minimizado (abre na barra de tarefas, sem roubar o foco).
func linhaInicio(exe string) string {
	return `"` + strings.ReplaceAll(exe, `"`, "") + `" -minimizado`
}

func caminhoDoPrograma() (string, error) { return os.Executable() }
