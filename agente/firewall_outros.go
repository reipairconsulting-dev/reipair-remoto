//go:build !windows

package main

func executarLiberacaoFirewall() int     { return 1 }
func verificarFirewallNaAbertura(string) {}
func liberarFirewallPeloBotao()          {}
