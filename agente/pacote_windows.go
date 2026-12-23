//go:build windows

package main

import (
	"errors"
	"fmt"
	"os"
	"runtime"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	pGetCurrentPackageFullName = windows.NewLazySystemDLL("kernel32.dll").NewProc("GetCurrentPackageFullName")
	pGetCurrentPackagePath     = windows.NewLazySystemDLL("kernel32.dll").NewProc("GetCurrentPackagePath")
)

// textoDoPacote chama GetCurrentPackageFullName ou GetCurrentPackagePath (mesma assinatura). Vazio = processo sem identidade de pacote.
func textoDoPacote(p *windows.LazyProc) string {
	if p.Find() != nil {
		return ""
	}
	var n uint32
	if r, _, _ := p.Call(uintptr(unsafe.Pointer(&n)), 0); windows.Errno(r) != windows.ERROR_INSUFFICIENT_BUFFER || n == 0 {
		return "" // APPMODEL_ERROR_NO_PACKAGE
	}
	b := make([]uint16, n)
	if r, _, _ := p.Call(uintptr(unsafe.Pointer(&n)), uintptr(unsafe.Pointer(&b[0]))); r != 0 {
		return ""
	}
	return windows.UTF16ToString(b)
}

func consultarPacote() bool {
	if textoDoPacote(pGetCurrentPackageFullName) == "" {
		return false
	}
	exe, err := os.Executable()
	return err == nil && exeNoPacote(exe, textoDoPacote(pGetCurrentPackagePath))
}

// ---- API do Windows (WinRT) da startupTask, por tabela virtual: sem biblioteca nova. Identificadores e ordem dos metodos conferidos em
// C:\Windows\System32\WinMetadata\Windows.ApplicationModel.winmd. ----

var (
	combase                 = windows.NewLazySystemDLL("combase.dll")
	pRoInitialize           = combase.NewProc("RoInitialize")
	pRoGetActivationFactory = combase.NewProc("RoGetActivationFactory")
	pWindowsCreateString    = combase.NewProc("WindowsCreateString")
	pWindowsDeleteString    = combase.NewProc("WindowsDeleteString")

	iidStartupTaskStatics = windows.GUID{Data1: 0xee5b60bd, Data2: 0xa148, Data3: 0x41a7, Data4: [8]byte{0xb2, 0x6e, 0xe8, 0xb8, 0x8a, 0x1e, 0x62, 0xf8}}
	iidAppInstanceStatics = windows.GUID{Data1: 0x9d11e77f, Data2: 0x9ea6, Data3: 0x47af, Data4: [8]byte{0xa6, 0xec, 0x46, 0x78, 0x4c, 0x5b, 0xa2, 0x54}}
	iidAsyncInfo          = windows.GUID{Data1: 0x00000036, Data4: [8]byte{0xc0, 0, 0, 0, 0, 0, 0, 0x46}}
)

// Posicoes na tabela virtual (0 a 2 = IUnknown, 3 a 5 = IInspectable).
const (
	vtQueryInterface    = 0
	vtRelease           = 2
	vtStaticsGetAsync   = 7 // IStartupTaskStatics
	vtTarefaPedir       = 6 // IStartupTask.RequestEnableAsync
	vtTarefaDesligar    = 7 // IStartupTask.Disable
	vtTarefaEstado      = 8 // IStartupTask.get_State
	vtOperacaoResultado = 8 // IAsyncOperation<T>.GetResults
	vtAsyncStatus       = 7 // IAsyncInfo.get_Status
	vtInstanciaArgs     = 7 // IAppInstanceStatics.GetActivatedEventArgs
	vtArgsKind          = 6 // IActivatedEventArgs.get_Kind
	ativacaoStartupTask = 1020
	prazoTarefaDeInicio = 10 * time.Second
)

// objWinRT e um ponteiro de interface COM.
type objWinRT struct{ vt *[16]uintptr }

func erroHR(r uintptr) error {
	if int32(r) < 0 {
		return fmt.Errorf("WinRT: HRESULT 0x%08x", uint32(r))
	}
	return nil
}

// chamar chama o metodo da posicao dada. A diretiva mantem vivos e parados os ponteiros convertidos em uintptr pelos chamadores (como em LazyProc.Call).
//
//go:uintptrescapes
func (o *objWinRT) chamar(pos int, args ...uintptr) error {
	r, _, _ := syscall.SyscallN(o.vt[pos], append([]uintptr{uintptr(unsafe.Pointer(o))}, args...)...)
	return erroHR(r)
}

func (o *objWinRT) soltar() {
	if o != nil {
		_, _, _ = syscall.SyscallN(o.vt[vtRelease], uintptr(unsafe.Pointer(o)))
	}
}

// filaWinRT atende um pedido por vez numa thread propria, que fica com o WinRT iniciado ate o programa sair. Encerrar e reiniciar o WinRT entre chamadas faz
// a proxima falhar as vezes com CO_E_SERVER_STOPPING.
var filaWinRT = sync.OnceValues(func() (chan<- func(), error) {
	if err := combase.Load(); err != nil {
		return nil, err
	}
	fila, pronta := make(chan func()), make(chan error)
	go func() {
		runtime.LockOSThread()           // nunca solta: a thread vive enquanto o programa viver
		r, _, _ := pRoInitialize.Call(1) // RO_INIT_MULTITHREADED
		err := erroHR(r)
		pronta <- err
		if err != nil {
			return
		}
		for f := range fila {
			f()
		}
	}()
	return fila, <-pronta
})

// comWinRT roda f na thread do WinRT.
func comWinRT(f func() error) error {
	fila, err := filaWinRT()
	if err != nil {
		return err
	}
	feito := make(chan error, 1)
	fila <- func() { feito <- f() }
	return <-feito
}

func hstring(s string) (uintptr, error) {
	u, err := windows.UTF16FromString(s)
	if err != nil {
		return 0, err
	}
	var h uintptr
	r, _, _ := pWindowsCreateString.Call(uintptr(unsafe.Pointer(&u[0])), uintptr(len(u)-1), uintptr(unsafe.Pointer(&h)))
	return h, erroHR(r)
}

func fabricaWinRT(classe string, iid *windows.GUID) (*objWinRT, error) {
	h, err := hstring(classe)
	if err != nil {
		return nil, err
	}
	defer pWindowsDeleteString.Call(h)
	var o *objWinRT
	r, _, _ := pRoGetActivationFactory.Call(h, uintptr(unsafe.Pointer(iid)), uintptr(unsafe.Pointer(&o)))
	if err := erroHR(r); err != nil {
		return nil, err
	}
	return o, nil
}

// esperarOperacao aguarda uma IAsyncOperation terminar e grava o resultado em saida.
func esperarOperacao(op *objWinRT, saida unsafe.Pointer) error {
	var info *objWinRT
	if err := op.chamar(vtQueryInterface, uintptr(unsafe.Pointer(&iidAsyncInfo)), uintptr(unsafe.Pointer(&info))); err != nil {
		return err
	}
	defer info.soltar()
	for limite := time.Now().Add(prazoTarefaDeInicio); ; time.Sleep(10 * time.Millisecond) {
		var st int32 // 0 = em andamento, 1 = pronta, 2 = cancelada, 3 = erro
		if err := info.chamar(vtAsyncStatus, uintptr(unsafe.Pointer(&st))); err != nil {
			return err
		}
		if st != 0 {
			return op.chamar(vtOperacaoResultado, uintptr(saida)) // cancelada ou com erro: GetResults devolve o HRESULT
		}
		if time.Now().After(limite) {
			return errors.New("o Windows nao respondeu sobre o inicio automatico")
		}
	}
}

// tarefaWinRT e a startupTask do manifesto pela API do Windows.
type tarefaWinRT struct{}

func (tarefaWinRT) com(f func(t *objWinRT) error) error {
	return comWinRT(func() error {
		fab, err := fabricaWinRT("Windows.ApplicationModel.StartupTask", &iidStartupTaskStatics)
		if err != nil {
			return err
		}
		defer fab.soltar()
		id, err := hstring(idTarefaInicio)
		if err != nil {
			return err
		}
		defer pWindowsDeleteString.Call(id)
		var op, tarefa *objWinRT
		if err := fab.chamar(vtStaticsGetAsync, id, uintptr(unsafe.Pointer(&op))); err != nil {
			return err
		}
		defer op.soltar()
		if err := esperarOperacao(op, unsafe.Pointer(&tarefa)); err != nil {
			return err
		}
		if tarefa == nil {
			return errors.New("startupTask ausente do manifesto")
		}
		defer tarefa.soltar()
		return f(tarefa)
	})
}

func (w tarefaWinRT) Estado() (e int32, err error) {
	err = w.com(func(t *objWinRT) error { return t.chamar(vtTarefaEstado, uintptr(unsafe.Pointer(&e))) })
	return e, err
}

func (w tarefaWinRT) Pedir() (e int32, err error) {
	err = w.com(func(t *objWinRT) error {
		var op *objWinRT
		if err := t.chamar(vtTarefaPedir, uintptr(unsafe.Pointer(&op))); err != nil {
			return err
		}
		defer op.soltar()
		return esperarOperacao(op, unsafe.Pointer(&e))
	})
	return e, err
}

func (w tarefaWinRT) Desligar() error {
	return w.com(func(t *objWinRT) error { return t.chamar(vtTarefaDesligar) })
}

// abertoPelaTarefaDeInicio: a startupTask nao passa -minimizado; quem diz que foi o Windows que abriu o programa e o tipo da ativacao.
func abertoPelaTarefaDeInicio() bool {
	var tipo int32
	err := comWinRT(func() error {
		fab, err := fabricaWinRT("Windows.ApplicationModel.AppInstance", &iidAppInstanceStatics)
		if err != nil {
			return err
		}
		defer fab.soltar()
		var args *objWinRT
		if err := fab.chamar(vtInstanciaArgs, uintptr(unsafe.Pointer(&args))); err != nil || args == nil {
			return err
		}
		defer args.soltar()
		return args.chamar(vtArgsKind, uintptr(unsafe.Pointer(&tipo)))
	})
	return err == nil && tipo == ativacaoStartupTask
}
