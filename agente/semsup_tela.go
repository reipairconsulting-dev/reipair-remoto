package main

// Tipos da parte "Acesso sem supervisao" da janela principal (2.3.65.25.8, item 1). Sem Windows: so o contrato entre a janela e a regra.

// estadoSemSup e o que a janela mostra do acesso sem supervisao.
type estadoSemSup struct {
	TemSenha bool
	Lojas    []string // nomes das lojas autorizadas
	Inicio   bool     // "Iniciar o ReiPair Remoto junto com o Windows" ligado
	Mensagem string   // aviso curto (erro ou confirmacao) para o dono
}

// comandosSemSup sao as acoes dos botoes; a janela as chama fora da thread de mensagens (podem demorar: Argon2id e rede).
type comandosSemSup interface {
	Criar(senha, confirmacao string, inicio bool) error
	Remover() error
	TirarLoja(loja string) error
	DefinirInicio(ligar bool) error
}
