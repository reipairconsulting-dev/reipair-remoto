// Package vp8 e um encaixe fino (cgo) sobre a libvpx (BSD-3-Clause) para
// codificar quadros I420 em VP8, modo tempo real, sem atraso de buffer.
package vp8

/*
#cgo pkg-config: vpx
#include <stdlib.h>
#include <string.h>
#include <vpx/vpx_encoder.h>
#include <vpx/vp8cx.h>

typedef struct {
	vpx_codec_ctx_t ctx;
	vpx_codec_enc_cfg_t cfg;
	vpx_image_t img;
	int w, h;
} enc_t;

// enc_set_bitrate muda so a taxa alvo (sem reiniciar o codificador).
static int enc_set_bitrate(enc_t *e, int kbps) {
	e->cfg.rc_target_bitrate = kbps;
	return vpx_codec_enc_config_set(&e->ctx, &e->cfg) == VPX_CODEC_OK ? 0 : -1;
}

static int enc_init(enc_t *e, int w, int h, int fps, int kbps, int threads, int cpuused, int resilient, int dropframe, int maxq) {
	const vpx_codec_iface_t *iface = vpx_codec_vp8_cx();
	vpx_codec_enc_cfg_t cfg;
	memset(e, 0, sizeof(*e));
	if (vpx_codec_enc_config_default(iface, &cfg, 0)) return -1;
	cfg.g_w = w;
	cfg.g_h = h;
	cfg.g_timebase.num = 1;
	cfg.g_timebase.den = 1000; // pts em milissegundos
	cfg.g_threads = threads;
	cfg.g_lag_in_frames = 0;
	cfg.g_error_resilient = resilient ? VPX_ERROR_RESILIENT_DEFAULT : 0;
	cfg.rc_end_usage = VPX_CBR;
	cfg.rc_target_bitrate = kbps;
	cfg.rc_min_quantizer = 4;
	cfg.rc_max_quantizer = maxq;
	cfg.rc_dropframe_thresh = dropframe;
	cfg.rc_buf_sz = 600;
	cfg.rc_buf_initial_sz = 400;
	cfg.rc_buf_optimal_sz = 500;
	cfg.kf_mode = VPX_KF_AUTO;
	cfg.kf_max_dist = fps * 10;
	if (vpx_codec_enc_init(&e->ctx, iface, &cfg, 0)) return -2;
	e->cfg = cfg;
	vpx_codec_control(&e->ctx, VP8E_SET_CPUUSED, cpuused);
	vpx_codec_control(&e->ctx, VP8E_SET_SCREEN_CONTENT_MODE, 1);
	vpx_codec_control(&e->ctx, VP8E_SET_NOISE_SENSITIVITY, 0);
	vpx_codec_control(&e->ctx, VP8E_SET_STATIC_THRESHOLD, 100);
	vpx_codec_control(&e->ctx, VP8E_SET_TOKEN_PARTITIONS, 2);
	e->w = w;
	e->h = h;
	return 0;
}

// enc_packet copia o primeiro pacote de quadro pendente para out. Devolve o
// tamanho (0 = sem saida) ou -2 se nao cabe em out_cap (need recebe o tamanho
// necessario; o pacote continua valido ate o proximo encode).
static int enc_packet(enc_t *e, unsigned char *out, int out_cap, int *is_key, int *need) {
	vpx_codec_iter_t it = NULL;
	const vpx_codec_cx_pkt_t *pkt;
	while ((pkt = vpx_codec_get_cx_data(&e->ctx, &it)) != NULL) {
		if (pkt->kind != VPX_CODEC_CX_FRAME_PKT) continue;
		*need = (int)pkt->data.frame.sz;
		if (*need > out_cap) return -2;
		memcpy(out, pkt->data.frame.buf, pkt->data.frame.sz);
		*is_key = (pkt->data.frame.flags & VPX_FRAME_IS_KEY) ? 1 : 0;
		return *need;
	}
	return 0;
}

// enc_encode codifica um quadro I420 contiguo (Y, depois U, depois V) e copia
// o primeiro pacote de quadro para out. Devolve o tamanho (0 = sem saida),
// -2 se out e pequeno demais (use enc_packet com um buffer maior) ou -1 em erro.
static int enc_encode(enc_t *e, unsigned char *buf, long long pts, unsigned long dur, int force_kf,
                      unsigned char *out, int out_cap, int *is_key, int *need) {
	vpx_image_t *img = &e->img;
	memset(img, 0, sizeof(*img));
	img->fmt = VPX_IMG_FMT_I420;
	img->w = img->d_w = e->w;
	img->h = img->d_h = e->h;
	img->x_chroma_shift = 1;
	img->y_chroma_shift = 1;
	img->bps = 12;
	img->planes[0] = buf;
	img->planes[1] = buf + (size_t)e->w * e->h;
	img->planes[2] = img->planes[1] + (size_t)(e->w / 2) * (e->h / 2);
	img->stride[0] = e->w;
	img->stride[1] = img->stride[2] = e->w / 2;

	vpx_enc_frame_flags_t flags = force_kf ? VPX_EFLAG_FORCE_KF : 0;
	vpx_codec_err_t err = vpx_codec_encode(&e->ctx, img, pts, dur, flags, VPX_DL_REALTIME);
	memset(img->planes, 0, sizeof(img->planes)); // nao reter ponteiro do Go
	if (err != VPX_CODEC_OK) return -1;
	return enc_packet(e, out, out_cap, is_key, need);
}

static void enc_close(enc_t *e) {
	vpx_codec_destroy(&e->ctx);
}
*/
import "C"

import (
	"errors"
	"fmt"
	"unsafe"
)

// Encoder codifica quadros I420 (Y, U, V contiguos) em VP8.
type Encoder struct {
	e      *C.enc_t
	w, h   int
	saida  []byte
	ultimo int64
}

// Opcoes do codificador. Zero em Threads/CpuUsed usa os padroes do E1.
type Opcoes struct {
	Largura, Altura int
	FPS, Kbps       int
	Threads         int  // padrao 2
	CpuUsed         int  // velocidade (0 a 16; maior = mais rapido e menos qualidade); padrao 8
	Resiliente      bool // modo resiliente a erro da libvpx (menos eficiente; a perda ja e coberta por NACK/PLI)
	MaxQ            int  // quantizador maximo (0 a 63; maior = respeita melhor a taxa, com menos qualidade); padrao 52
	DropFrame       int  // limiar de descarte de quadros do controle de taxa (0 = nunca descarta)
}

// tamanhoInicialSaida: quadro-chave de tela com texto fino pode passar de w*h
// bytes; comeca folgado e Codificar ainda cresce o buffer se precisar.
func tamanhoInicialSaida(w, h int) int { return max(w*h*2, 256<<10) }

// Novo cria um codificador VP8. w e h devem ser pares.
func Novo(o Opcoes) (*Encoder, error) {
	w, h := o.Largura, o.Altura
	threads, cpuUsed := o.Threads, o.CpuUsed
	if threads <= 0 {
		threads = 2
	}
	if cpuUsed == 0 {
		cpuUsed = 8
	}
	resiliente := C.int(0)
	if o.Resiliente {
		resiliente = 1
	}
	maxq := o.MaxQ
	if maxq <= 0 {
		maxq = 52
	}
	fps, kbps := o.FPS, o.Kbps
	if w%2 != 0 || h%2 != 0 || w <= 0 || h <= 0 {
		return nil, errors.New("largura e altura devem ser pares e positivas")
	}
	e := (*C.enc_t)(C.malloc(C.size_t(unsafe.Sizeof(C.enc_t{}))))
	if e == nil {
		return nil, errors.New("libvpx: sem memoria para o codificador")
	}
	if rc := C.enc_init(e, C.int(w), C.int(h), C.int(fps), C.int(kbps), C.int(threads), C.int(cpuUsed), resiliente, C.int(o.DropFrame), C.int(maxq)); rc != 0 {
		C.free(unsafe.Pointer(e))
		return nil, fmt.Errorf("libvpx: falha ao iniciar codificador (codigo %d)", int(rc))
	}
	return &Encoder{e: e, w: w, h: h, saida: make([]byte, tamanhoInicialSaida(w, h)), ultimo: -1}, nil
}

// Codificar codifica um quadro. i420 deve ter w*h*3/2 bytes. O slice devolvido
// vale ate a proxima chamada. Devolve nil quando o codificador nao gerou saida.
func (c *Encoder) Codificar(i420 []byte, ptsMs int64, durMs int, forcarChave bool) (dados []byte, chave bool, err error) {
	if len(i420) < c.w*c.h*3/2 {
		return nil, false, errors.New("buffer I420 menor que o esperado")
	}
	if ptsMs <= c.ultimo { // libvpx exige pts crescente
		ptsMs = c.ultimo + 1
	}
	c.ultimo = ptsMs
	if durMs < 1 {
		durMs = 1
	}
	var ehChave, precisa C.int
	f := C.int(0)
	if forcarChave {
		f = 1
	}
	n := C.enc_encode(c.e, (*C.uchar)(unsafe.Pointer(&i420[0])), C.longlong(ptsMs), C.ulong(durMs), f,
		(*C.uchar)(unsafe.Pointer(&c.saida[0])), C.int(len(c.saida)), &ehChave, &precisa)
	if n == -2 {
		// O pacote nao coube (erro -2): cresce o buffer e le o MESMO pacote de novo
		// (a libvpx o mantem ate o proximo encode). Sem isso o quadro se perdia e a
		// sessao caia.
		c.saida = make([]byte, max(int(precisa)*2, 2*len(c.saida)))
		n = C.enc_packet(c.e, (*C.uchar)(unsafe.Pointer(&c.saida[0])), C.int(len(c.saida)), &ehChave, &precisa)
	}
	if n < 0 {
		return nil, false, fmt.Errorf("libvpx: erro ao codificar (codigo %d)", int(n))
	}
	if n == 0 {
		return nil, false, nil
	}
	return c.saida[:int(n)], ehChave != 0, nil
}

// DefinirKbps muda a taxa alvo em tempo de execucao.
func (c *Encoder) DefinirKbps(kbps int) error {
	if kbps < 50 {
		kbps = 50
	}
	if rc := C.enc_set_bitrate(c.e, C.int(kbps)); rc != 0 {
		return errors.New("libvpx: falha ao mudar a taxa de bits")
	}
	return nil
}

// Fechar libera o codificador.
func (c *Encoder) Fechar() {
	if c.e != nil {
		C.enc_close(c.e)
		C.free(unsafe.Pointer(c.e))
		c.e = nil
	}
}
