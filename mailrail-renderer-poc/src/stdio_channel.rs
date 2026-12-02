//! Un canal de stdout al que el código de las dependencias no puede escribir.
//!
//! `blitz-html` imprime diagnósticos de parseo HTML5 con `println!`, y `blitz-dom`
//! puede imprimir cuando un documento no tiene ningún elemento que maquetar. Un
//! protocolo que lee "la última línea de stdout" es corrompible por cualquier
//! documento. Antes de inicializar Blitz, el renderizador:
//!
//! 1. duplica el stdout real (la tubería del protocolo) a un descriptor privado;
//! 2. mueve stderr a fd 1, para que cada `println!` de una librería, mensaje
//!    de pánico y `printf` suelto caiga en el flujo de diagnóstico;
//! 3. escribe los frames del protocolo solo en el descriptor guardado.
//!
//! En Unix esto es `dup` + `dup2`. En Windows el equivalente duplica el handle
//! de stdout y apunta el `STD_OUTPUT_HANDLE` del proceso a stderr. La ruta
//! Windows está implementada pero no se ha ejercitado en este entorno; véase
//! `docs/renderer/ipc-protocol.md`.

use std::fs::File;

#[cfg(unix)]
pub fn take_protocol_stdout() -> Result<File, String> {
    use std::os::fd::FromRawFd;

    extern "C" {
        fn dup(fd: i32) -> i32;
        fn dup2(old_fd: i32, new_fd: i32) -> i32;
    }

    // SAFETY: ambas llamadas son operaciones de descriptor sobre este proceso y
    // ninguna lee ni escribe memoria. El descriptor duplicado se envuelve de
    // inmediato en un File para cerrarlo exactamente una vez.
    unsafe {
        let saved = dup(1);
        if saved < 0 {
            return Err(format!(
                "protocol: cannot duplicate stdout: {}",
                std::io::Error::last_os_error()
            ));
        }
        if dup2(2, 1) < 0 {
            return Err(format!(
                "protocol: cannot move stderr onto stdout: {}",
                std::io::Error::last_os_error()
            ));
        }
        Ok(File::from_raw_fd(saved))
    }
}

#[cfg(windows)]
pub fn take_protocol_stdout() -> Result<File, String> {
    use std::ffi::c_void;
    use std::os::windows::io::FromRawHandle;

    type Handle = *mut c_void;
    const STD_ERROR_HANDLE: u32 = 0xFFFF_FFF4;
    const STD_OUTPUT_HANDLE: u32 = 0xFFFF_FFF5;
    const DUPLICATE_SAME_ACCESS: u32 = 0x0000_0002;

    extern "system" {
        fn GetStdHandle(which: u32) -> Handle;
        fn SetStdHandle(which: u32, handle: Handle) -> i32;
        fn GetCurrentProcess() -> Handle;
        fn DuplicateHandle(
            source_process: Handle,
            source_handle: Handle,
            target_process: Handle,
            target_handle: *mut Handle,
            desired_access: u32,
            inherit_handle: i32,
            options: u32,
        ) -> i32;
    }

    // SAFETY: los handles vienen de los handles estándar del proceso y el
    // duplicado lo posee el File devuelto. Ningún puntero sobrevive a la función.
    unsafe {
        let stdout = GetStdHandle(STD_OUTPUT_HANDLE);
        let stderr = GetStdHandle(STD_ERROR_HANDLE);
        if stdout.is_null() || stdout == usize::MAX as Handle {
            return Err("protocol: there is no stdout handle".to_string());
        }
        if stderr.is_null() || stderr == usize::MAX as Handle {
            return Err("protocol: there is no stderr handle".to_string());
        }
        let mut saved: Handle = std::ptr::null_mut();
        if DuplicateHandle(
            GetCurrentProcess(),
            stdout,
            GetCurrentProcess(),
            &mut saved,
            0,
            0,
            DUPLICATE_SAME_ACCESS,
        ) == 0
        {
            return Err(format!(
                "protocol: cannot duplicate stdout handle: {}",
                std::io::Error::last_os_error()
            ));
        }
        if SetStdHandle(STD_OUTPUT_HANDLE, stderr) == 0 {
            return Err(format!(
                "protocol: cannot point stdout at stderr: {}",
                std::io::Error::last_os_error()
            ));
        }
        Ok(File::from_raw_handle(saved))
    }
}

#[cfg(not(any(unix, windows)))]
pub fn take_protocol_stdout() -> Result<File, String> {
    Err("protocol: this platform has no stdout isolation strategy".to_string())
}
