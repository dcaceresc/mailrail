//! Job Object de Windows: el proceso hijo no sobrevive al cliente y su memoria
//! tiene techo.
//!
//! Es la única pieza de aislamiento que el sistema operativo aplica hoy sobre el
//! renderizador. Un Job Object retiene al hijo como miembro del trabajo; con
//! `JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE` el cierre del último handle del trabajo
//! —porque el cliente termina ordenadamente o porque lo matan— termina todos sus
//! procesos, así que un renderizador atascado no queda huérfano. Con
//! `JOB_OBJECT_LIMIT_PROCESS_MEMORY` el techo es sobre memoria comprometida: una
//! asignación por encima falla dentro del hijo en vez de agotar la máquina.
//!
//! Los límites no se dan por puestos: [`ChildJob::report`] consulta el trabajo y
//! devuelve lo que el sistema operativo declara, con el motivo cuando no se pudo
//! aplicar. En una plataforma sin Job Objects `create` falla y el cliente
//! informa que el proceso queda sin confinar, en vez de simular un límite que no
//! existe. El confinamiento del sistema de archivos y de la red no está aquí y
//! no existe todavía: véase `docs/renderer/security-validation.md` §5.

use std::io;

/// Techo por defecto de memoria comprometida del renderizador: 512 MiB.
///
/// El proceso real compromete entre 6 y 9 MiB para maquetar los fixtures más
/// pesados del corpus (medido con `PrivateMemorySize64` mientras renderiza), así
/// que el techo deja más de cincuenta veces ese margen y sigue siendo un número
/// que un documento hostil no puede superar.
pub const DEFAULT_MEMORY_LIMIT_BYTES: u64 = 512 * 1024 * 1024;

/// Los límites que se piden al sistema operativo para el proceso hijo.
#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub struct JobLimits {
    /// Techo de memoria comprometida en bytes; `0` no pide techo.
    pub memory_bytes: u64,
    /// Si cerrar el trabajo termina sus procesos.
    pub kill_on_close: bool,
}

impl Default for JobLimits {
    fn default() -> Self {
        Self {
            memory_bytes: DEFAULT_MEMORY_LIMIT_BYTES,
            kill_on_close: true,
        }
    }
}

/// Lo que el sistema operativo confirmó, no lo que se pidió.
#[derive(Debug, Clone, PartialEq, Eq, Default)]
pub struct JobReport {
    /// Techo de memoria comprometida que el trabajo declara, leído de vuelta.
    pub memory_limit_bytes: Option<u64>,
    /// El cierre del trabajo termina sus procesos, leído de vuelta.
    pub kill_on_close: bool,
    /// Por qué no se aplicó, cuando no se aplicó.
    pub unavailable: Option<String>,
}

impl JobReport {
    /// Un informe que declara el límite sin aplicar y por qué.
    pub fn unenforceable(reason: impl Into<String>) -> Self {
        Self {
            unavailable: Some(reason.into()),
            ..Self::default()
        }
    }
}

/// Un Job Object con los límites pedidos; al cerrarlo, sus procesos mueren.
pub struct ChildJob {
    #[cfg(windows)]
    // El handle se guarda como `usize` para que `ChildJob` siga siendo `Send`:
    // un handle de Windows se puede cerrar desde cualquier hilo y el valor nunca
    // se desreferencia en Rust, solo viaja de vuelta a `kernel32`.
    handle: usize,
}

impl ChildJob {
    /// Crea el trabajo y le escribe los límites. No hay procesos todavía.
    pub fn create(limits: JobLimits) -> io::Result<Self> {
        platform::create(limits)
    }

    /// Hace miembro del trabajo al proceso `pid`.
    pub fn assign(&self, pid: u32) -> io::Result<()> {
        platform::assign(self, pid)
    }

    /// Consulta el trabajo: el techo y el kill-on-close que el sistema
    /// operativo declara, o el motivo por el que no hay nada que declarar.
    pub fn report(&self) -> JobReport {
        platform::report(self)
    }
}

#[cfg(windows)]
mod platform {
    use std::ffi::c_void;
    use std::io;

    use super::{ChildJob, JobLimits, JobReport};

    type Handle = *mut c_void;

    const JOB_OBJECT_LIMIT_PROCESS_MEMORY: u32 = 0x0000_0100;
    const JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE: u32 = 0x0000_2000;
    /// `JobObjectExtendedLimitInformation` en `JOBOBJECTINFOCLASS`.
    const EXTENDED_LIMIT_INFORMATION_CLASS: u32 = 9;
    const PROCESS_TERMINATE: u32 = 0x0001;
    const PROCESS_SET_QUOTA: u32 = 0x0100;

    #[repr(C)]
    #[derive(Default)]
    struct BasicLimitInformation {
        per_process_user_time_limit: i64,
        per_job_user_time_limit: i64,
        limit_flags: u32,
        minimum_working_set_size: usize,
        maximum_working_set_size: usize,
        active_process_limit: u32,
        affinity: usize,
        priority_class: u32,
        scheduling_class: u32,
    }

    #[repr(C)]
    #[derive(Default)]
    struct IoCounters {
        read_operations: u64,
        write_operations: u64,
        other_operations: u64,
        read_bytes: u64,
        write_bytes: u64,
        other_bytes: u64,
    }

    #[repr(C)]
    #[derive(Default)]
    struct ExtendedLimitInformation {
        basic: BasicLimitInformation,
        io: IoCounters,
        process_memory_limit: usize,
        job_memory_limit: usize,
        peak_process_memory_used: usize,
        peak_job_memory_used: usize,
    }

    // El tamaño lo fija la ABI de Windows. Si el diseño de estas estructuras
    // cambiara, la consulta devolvería basura y las pruebas de límites
    // fallarían; esta comprobación lo detecta al compilar.
    #[cfg(target_pointer_width = "64")]
    const _: () = assert!(std::mem::size_of::<ExtendedLimitInformation>() == 144);

    extern "system" {
        fn CreateJobObjectW(attributes: *const c_void, name: *const u16) -> Handle;
        fn SetInformationJobObject(job: Handle, class: u32, info: *const c_void, length: u32) -> i32;
        fn QueryInformationJobObject(
            job: Handle,
            class: u32,
            info: *mut c_void,
            length: u32,
            returned: *mut u32,
        ) -> i32;
        fn AssignProcessToJobObject(job: Handle, process: Handle) -> i32;
        fn OpenProcess(access: u32, inherit: i32, pid: u32) -> Handle;
        fn CloseHandle(handle: Handle) -> i32;
    }

    pub(super) fn create(limits: JobLimits) -> io::Result<ChildJob> {
        // SAFETY: ambos punteros son nulos, que es «sin atributos de seguridad y
        // sin nombre». El handle devuelto lo posee el `ChildJob`.
        let raw = unsafe { CreateJobObjectW(std::ptr::null(), std::ptr::null()) };
        if raw.is_null() {
            return Err(io::Error::last_os_error());
        }
        let job = ChildJob {
            handle: raw as usize,
        };
        let mut info = ExtendedLimitInformation::default();
        if limits.kill_on_close {
            info.basic.limit_flags |= JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE;
        }
        if limits.memory_bytes > 0 {
            info.basic.limit_flags |= JOB_OBJECT_LIMIT_PROCESS_MEMORY;
            info.process_memory_limit = match usize::try_from(limits.memory_bytes) {
                Ok(bytes) => bytes,
                Err(_) => {
                    return Err(io::Error::new(
                        io::ErrorKind::InvalidInput,
                        "the memory limit does not fit a pointer on this platform",
                    ))
                }
            };
        }
        // SAFETY: `info` tiene el diseño de `JOBOBJECT_EXTENDED_LIMIT_INFORMATION`
        // y se pasa su tamaño real; la llamada solo lee esa memoria.
        let status = unsafe {
            SetInformationJobObject(
                raw,
                EXTENDED_LIMIT_INFORMATION_CLASS,
                (&info as *const ExtendedLimitInformation).cast(),
                std::mem::size_of::<ExtendedLimitInformation>() as u32,
            )
        };
        if status == 0 {
            // `job` se descarta aquí: su Drop cierra el handle.
            return Err(io::Error::last_os_error());
        }
        Ok(job)
    }

    pub(super) fn assign(job: &ChildJob, pid: u32) -> io::Result<()> {
        // `AssignProcessToJobObject` exige estos dos derechos sobre el proceso.
        // SAFETY: `OpenProcess` solo devuelve un handle; ningún puntero sobrevive.
        let process = unsafe { OpenProcess(PROCESS_SET_QUOTA | PROCESS_TERMINATE, 0, pid) };
        if process.is_null() {
            return Err(io::Error::last_os_error());
        }
        // SAFETY: los dos handles son válidos y los posee este proceso.
        let status = unsafe { AssignProcessToJobObject(job.handle as Handle, process) };
        let result = if status == 0 {
            Err(io::Error::last_os_error())
        } else {
            Ok(())
        };
        // SAFETY: el handle se abrió aquí y no se usa después.
        unsafe {
            CloseHandle(process);
        }
        result
    }

    pub(super) fn report(job: &ChildJob) -> JobReport {
        let mut info = ExtendedLimitInformation::default();
        let mut returned = 0_u32;
        // SAFETY: `info` tiene el diseño que la clase espera y se pasa su
        // tamaño; la llamada escribe como mucho ese tamaño.
        let status = unsafe {
            QueryInformationJobObject(
                job.handle as Handle,
                EXTENDED_LIMIT_INFORMATION_CLASS,
                (&mut info as *mut ExtendedLimitInformation).cast(),
                std::mem::size_of::<ExtendedLimitInformation>() as u32,
                &mut returned,
            )
        };
        if status == 0 {
            return JobReport::unenforceable(format!(
                "cannot query the job object: {}",
                io::Error::last_os_error()
            ));
        }
        JobReport {
            memory_limit_bytes: if info.basic.limit_flags & JOB_OBJECT_LIMIT_PROCESS_MEMORY != 0 {
                u64::try_from(info.process_memory_limit).ok()
            } else {
                None
            },
            kill_on_close: info.basic.limit_flags & JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE != 0,
            unavailable: None,
        }
    }

    impl Drop for ChildJob {
        fn drop(&mut self) {
            // SAFETY: es el único cierre de este handle; con
            // `JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE` esta llamada termina los
            // procesos del trabajo.
            unsafe {
                CloseHandle(self.handle as Handle);
            }
        }
    }
}

#[cfg(not(windows))]
mod platform {
    use std::io;

    use super::{ChildJob, JobLimits, JobReport};

    pub(super) fn create(_limits: JobLimits) -> io::Result<ChildJob> {
        Err(io::Error::new(
            io::ErrorKind::Unsupported,
            "no job objects on this platform: the renderer runs without a memory cap and is not \
             tied to the client's lifetime; Landlock and seccomp are pending \
             (docs/renderer/security-validation.md §5)",
        ))
    }

    pub(super) fn assign(_job: &ChildJob, _pid: u32) -> io::Result<()> {
        Err(io::Error::new(
            io::ErrorKind::Unsupported,
            "no job objects on this platform",
        ))
    }

    pub(super) fn report(_job: &ChildJob) -> JobReport {
        JobReport::unenforceable("no job objects on this platform")
    }
}
