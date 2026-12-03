//! Confinamiento del sistema de archivos y de la red del propio proceso con
//! Landlock y seccomp.
//!
//! `--sandbox-root <dir>` es el confinamiento de D.10 (§5.3): el renderizador
//! crea un *ruleset* de Landlock que cubre todos los accesos al sistema de
//! archivos que el kernel soporta, concede lectura, ejecución y listado solo
//! bajo la raíz pedida —más las rutas que el motor necesita para arrancar:
//! fuentes, configuración y cachés de fontconfig, y las bibliotecas que
//! `dlopen` carga al consultarlas— y se restringe a sí mismo con
//! `restrict_self` **antes de leer el documento**. Después de
//! `restrict_self` el rechazo no es una comparación de rutas de la aplicación:
//! lo emite el kernel.
//!
//! El *ruleset* cubre también las escrituras (todas denegadas): el camino de
//! `ipc` y `outline` no escribe archivos, así que el confinamiento es de solo
//! lectura sin coste. `render` no acepta `--sandbox-root` precisamente porque
//! tiene que escribir el PNG de salida.
//!
//! La misma bandera añade la mitad de red (§5.3.1): un filtro `seccomp`
//! clásico BPF, instalado con `prctl(PR_SET_SECCOMP, SECCOMP_MODE_FILTER)`
//! con el bit `PR_SET_NO_NEW_PRIVS` ya puesto, deniega la creación de sockets
//! con `EAFNOSUPPORT` y las llamadas de conexión (`connect`, `bind`, `listen`,
//! `accept`, `send*`, `recv*`) con `EACCES`, y permite todo lo demás. Una
//! llamada equivocada falla limpia —no mata el proceso— y el error se reporta;
//! `socket-probe` lo demuestra contra el binario real.
//!
//! Falla cerrado: si el kernel no puede aplicar el *ruleset* ni el filtro —
//! kernel antiguo, Landlock deshabilitado, seccomp sin filtros, ruta de la
//! raíz inexistente— el proceso termina con el código de salida 3 y un mensaje
//! claro, y nunca sigue sin confinamiento fingiendo que hay sandbox.
//!
//! La implementación usa las llamadas al sistema de `libc` (ya enlazada, sin
//! crates nuevos): `landlock_create_ruleset`, `landlock_add_rule`,
//! `landlock_restrict_self`, `prctl(PR_SET_NO_NEW_PRIVS)` y
//! `prctl(PR_SET_SECCOMP)`. Solo Linux; en cualquier otra plataforma `apply`
//! devuelve un error y el proceso no arranca.

use std::path::Path;

use serde::Serialize;

/// Lo que el kernel y la línea de órdenes dejaron aplicar.
///
/// `initialize` lo declara en `features.sandbox` para que el cliente pueda
/// distinguir «confinado de verdad» de «no pedido» y de «no disponible».
#[derive(Debug, Clone, Serialize)]
pub struct SandboxStatus {
    /// La línea de órdenes pidió `--sandbox-root`.
    pub requested: bool,
    /// El kernel confirmó el confinamiento. Solo puede ser verdadero con
    /// `requested`, y un `active: false` con `requested: true` nunca se
    /// declara: el proceso termina antes con el código 3.
    pub active: bool,
    /// El kernel de esta máquina soporta Landlock (sondeo de la ABI, no un
    /// intento fallido).
    pub supported: bool,
    /// `"landlock"` cuando hay soporte; `"none"` en el resto.
    pub mechanism: Option<&'static str>,
    /// Versión de la ABI de Landlock del kernel, cuando hay soporte.
    pub abi: Option<u32>,
    /// La raíz canónica aplicada, cuando hay confinamiento.
    pub root: Option<String>,
    /// La mitad de red la pide la misma bandera: `requested` la cubre.
    pub network_requested: bool,
    /// El kernel confirmó el filtro de red. Solo verdadero con `requested`,
    /// y un falso con `requested: true` nunca se declara: el proceso termina
    /// antes con el código 3.
    pub network_active: bool,
    /// `"seccomp"` cuando el kernel soporta filtros; `"none"` en el resto.
    pub network_mechanism: Option<&'static str>,
}

/// El estado sin `--sandbox-root`: el sondeo de la ABI se hace igual, porque
/// es la única forma honesta de decir si el kernel soportaría el confinamiento.
pub fn probe_status() -> SandboxStatus {
    let (supported, abi) = probe();
    SandboxStatus {
        requested: false,
        active: false,
        supported,
        mechanism: Some(if supported { "landlock" } else { "none" }),
        abi,
        root: None,
        network_requested: false,
        network_active: false,
        network_mechanism: Some(if probe_network_supported() {
            "seccomp"
        } else {
            "none"
        }),
    }
}

/// Aplica el confinamiento con la raíz pedida. Después de devolver `Ok`, el
/// kernel deniega todo acceso al sistema de archivos que no esté en las reglas
/// y toda creación o conexión de sockets.
pub fn apply(root: &Path) -> Result<SandboxStatus, String> {
    sandbox_apply(root)
}

#[cfg(target_os = "linux")]
mod linux {
    use std::ffi::c_long;
    use std::ffi::c_void;
    use std::fs::File;
    use std::io::ErrorKind;
    use std::os::unix::io::{AsRawFd, FromRawFd};
    use std::path::{Path, PathBuf};

    use super::SandboxStatus;

    /// Números de llamada del sistema en la ABI genérica de Linux, la misma en
    /// todas las arquitecturas soportadas.
    const SYS_LANDLOCK_CREATE_RULESET: c_long = 444;
    const SYS_LANDLOCK_ADD_RULE: c_long = 445;
    const SYS_LANDLOCK_RESTRICT_SELF: c_long = 446;
    const SYS_PRCTL: c_long = 157;

    const LANDLOCK_CREATE_RULESET_VERSION: u32 = 1;
    const LANDLOCK_RULE_PATH_BENEATH: c_long = 1;
    const PR_SET_NO_NEW_PRIVS: c_long = 38;
    const PR_GET_SECCOMP: c_long = 21;
    const PR_SET_SECCOMP: c_long = 22;

    /// Todo el mecanismo de red depende de la tabla de números de llamada de
    /// la arquitectura; donde no la hay, `apply_network` falla cerrado.
    #[cfg(any(target_arch = "x86_64", target_arch = "aarch64"))]
    const SECCOMP_MODE_FILTER: c_long = 2;
    #[cfg(any(target_arch = "x86_64", target_arch = "aarch64"))]
    pub(super) const SECCOMP_RET_ALLOW: u32 = 0x7fff_0000;
    #[cfg(any(target_arch = "x86_64", target_arch = "aarch64"))]
    pub(super) const SECCOMP_RET_ERRNO: u32 = 0x0005_0000;
    #[cfg(any(target_arch = "x86_64", target_arch = "aarch64"))]
    const SECCOMP_RET_DATA: u32 = 0x0000_ffff;
    /// EAFNOSUPPORT: lo que responde un `socket` de una familia que el kernel
    /// no tiene. Es lo que ve una llamada equivocada de creación de socket.
    #[cfg(any(target_arch = "x86_64", target_arch = "aarch64"))]
    pub(super) const EAFNOSUPPORT: u32 = 97;
    /// EACCES: lo que responde el filtro a una llamada de conexión
    /// (`connect`, `send*`, `recv*`) sin socket que la sostenga.
    #[cfg(any(target_arch = "x86_64", target_arch = "aarch64"))]
    pub(super) const EACCES: u32 = 13;

    /// Bits de `handled_access_fs` de la ABI 1 (kernel 5.13): todos los
    /// accesos al sistema de archivos que el confinamiento deniega si no hay
    /// una regla que los conceda.
    pub(super) const BASE_ACCESS_FS: u64 = (1 << 0) // EXECUTE
        | (1 << 1) // WRITE_FILE
        | (1 << 2) // READ_FILE
        | (1 << 3) // READ_DIR
        | (1 << 4) // REMOVE_DIR
        | (1 << 5) // REMOVE_FILE
        | (1 << 6) // MAKE_CHAR
        | (1 << 7) // MAKE_DIR
        | (1 << 8) // MAKE_REG
        | (1 << 9) // MAKE_SOCK
        | (1 << 10) // MAKE_FIFO
        | (1 << 11) // MAKE_BLOCK
        | (1 << 12); // MAKE_SYM
    /// ABI 2 (5.19): REFER.
    pub(super) const REFER: u64 = 1 << 13;
    /// ABI 3 (6.2): TRUNCATE.
    pub(super) const TRUNCATE: u64 = 1 << 14;
    /// ABI 4 (6.7): IOCTL_DEV. A partir de ahí los bits del sistema de
    /// archivos no cambian: la ABI 5 y 6 añaden red y dominios que este
    /// ruleset no maneja.
    pub(super) const IOCTL_DEV: u64 = 1 << 15;

    /// Lo que la raíz del documento recibe: leer, ejecutar y listar.
    const ROOT_ACCESS: u64 = (1 << 0) | (1 << 2) | (1 << 3);
    /// Lo que reciben fontconfig y los directorios de fuentes: leer y listar,
    /// nunca ejecutar ni escribir.
    const READ_ACCESS: u64 = (1 << 2) | (1 << 3);
    /// Lo que reciben los directorios de bibliotecas que `dlopen` abre en
    /// caliente (libfontconfig, resuelto por fontique en la primera consulta
    /// de fuentes, ya después del confinamiento): leer y ejecutar, sin
    /// listado. La resolución de rutas no necesita `READ_DIR`, así que un
    /// `dlopen` no puede usar estas reglas para explorar el sistema.
    const LIB_ACCESS: u64 = (1 << 0) | (1 << 2);
    /// Solo lectura, para la caché del cargador dinámico.
    const READ_FILE_ONLY: u64 = 1 << 2;

    extern "C" {
        fn syscall(number: c_long, ...) -> c_long;
    }

    #[repr(C)]
    struct RulesetAttr {
        handled_access_fs: u64,
    }

    #[repr(C)]
    struct PathBeneathAttr {
        allowed_access: u64,
        parent_fd: i32,
    }

    /// Directorios de fuentes y de configuración de fontconfig que el motor
    /// consulta al maquetar el primer texto. Una ruta que no existe aquí no
    /// añade regla: ese `open` fallido no es un fallo del confinamiento.
    pub(super) fn font_paths() -> Vec<PathBuf> {
        let mut paths: Vec<PathBuf> = [
            "/usr/share/fonts",
            "/usr/local/share/fonts",
            "/usr/share/X11/fonts",
            "/usr/X11R6/lib/X11/fonts",
            "/etc/fonts",
            "/usr/share/fontconfig",
            "/usr/local/share/fontconfig",
            "/var/cache/fontconfig",
        ]
        .iter()
        .map(PathBuf::from)
        .collect();
        if let Some(home) = std::env::var_os("HOME") {
            let home = PathBuf::from(home);
            paths.push(home.join(".fonts"));
            paths.push(home.join(".local/share/fonts"));
        }
        if let Some(data) = std::env::var_os("XDG_DATA_HOME") {
            paths.push(PathBuf::from(data).join("fonts"));
        }
        if let Some(cache) = std::env::var_os("XDG_CACHE_HOME") {
            paths.push(PathBuf::from(cache).join("fontconfig"));
        }
        if let Some(config) = std::env::var_os("XDG_CONFIG_HOME") {
            paths.push(PathBuf::from(config).join("fontconfig"));
        }
        paths
    }

    /// Directorios que el cargador dinámico recorre en un `dlopen` posterior
    /// al confinamiento.
    fn library_paths() -> Vec<PathBuf> {
        [
            "/usr/lib",
            "/usr/lib64",
            "/lib",
            "/lib64",
            "/usr/lib/x86_64-linux-gnu",
            "/usr/lib/aarch64-linux-gnu",
        ]
        .iter()
        .map(PathBuf::from)
        .collect()
    }

    /// Los bits que el ruleset maneja: todos los accesos al sistema de
    /// archivos que esta ABI soporta, para que todo lo no concedido quede
    /// denegado en vez de quedarse fuera del confinamiento.
    pub(super) fn handled_access_fs(abi: u32) -> u64 {
        let mut bits = BASE_ACCESS_FS;
        if abi >= 2 {
            bits |= REFER;
        }
        if abi >= 3 {
            bits |= TRUNCATE;
        }
        if abi >= 4 {
            bits |= IOCTL_DEV;
        }
        bits
    }

    /// `landlock_create_ruleset(NULL, 0, LANDLOCK_CREATE_RULESET_VERSION)`
    /// devuelve la versión de la ABI o un error: ENOSYS sin soporte en el
    /// kernel, EOPNOTSUPP con Landlock deshabilitado en el LSM.
    fn probe_abi_raw() -> Result<u32, std::io::Error> {
        let value = unsafe {
            syscall(
                SYS_LANDLOCK_CREATE_RULESET,
                std::ptr::null::<c_void>(),
                0usize,
                LANDLOCK_CREATE_RULESET_VERSION,
            )
        };
        if value < 0 {
            Err(std::io::Error::last_os_error())
        } else {
            Ok(value as u32)
        }
    }

    pub(super) fn probe() -> (bool, Option<u32>) {
        match probe_abi_raw() {
            Ok(abi) if abi >= 1 => (true, Some(abi)),
            _ => (false, None),
        }
    }

    fn ruleset_fd(abi: u32) -> Result<File, String> {
        let attr = RulesetAttr {
            handled_access_fs: handled_access_fs(abi),
        };
        let fd = unsafe {
            syscall(
                SYS_LANDLOCK_CREATE_RULESET,
                &attr as *const RulesetAttr as *const c_void,
                std::mem::size_of::<RulesetAttr>(),
                0u32,
            )
        };
        if fd < 0 {
            return Err(format!(
                "sandbox: the kernel refused to create the Landlock ruleset: {}",
                std::io::Error::last_os_error()
            ));
        }
        // El fd viene crudo: `File` lo adopta y lo cierra al soltarlo.
        Ok(unsafe { File::from_raw_fd(fd as i32) })
    }

    fn add_beneath(
        ruleset: &File,
        path: &Path,
        allowed_access: u64,
        keep: &mut Vec<File>,
    ) -> Result<(), String> {
        let parent = match File::open(path) {
            Ok(file) => file,
            Err(error) if error.kind() == ErrorKind::NotFound => {
                // Una ruta opcional (una fuente que esta máquina no tiene) no
                // es un fallo del confinamiento.
                return Ok(());
            }
            Err(error) => {
                return Err(format!(
                    "sandbox: cannot open {} for the Landlock rule: {error}",
                    path.display()
                ))
            }
        };
        let attr = PathBeneathAttr {
            allowed_access,
            parent_fd: parent.as_raw_fd(),
        };
        let result = unsafe {
            syscall(
                SYS_LANDLOCK_ADD_RULE,
                ruleset.as_raw_fd(),
                LANDLOCK_RULE_PATH_BENEATH,
                &attr as *const PathBeneathAttr as *const c_void,
                0u32,
            )
        };
        if result < 0 {
            return Err(format!(
                "sandbox: the kernel refused the Landlock rule for {}: {}",
                path.display(),
                std::io::Error::last_os_error()
            ));
        }
        // El fd del padre tiene que seguir vivo hasta `restrict_self`: el
        // ruleset toma prestado el objeto de archivo.
        keep.push(parent);
        Ok(())
    }

    /// Números de las llamadas del sistema que el filtro de red deniega. No
    /// son genéricos como los de Landlock (444–446, la misma tabla en toda
    /// arquitectura): cada arquitectura lleva los suyos.
    #[cfg(any(target_arch = "x86_64", target_arch = "aarch64"))]
    pub(super) mod socket_numbers {
        use std::ffi::c_long;

        /// Creación de sockets: `socket` y `socketpair`. Los deniega el filtro
        /// con EAFNOSUPPORT.
        #[cfg(target_arch = "x86_64")]
        pub(crate) const CREATION: [c_long; 2] = [41, 53];
        #[cfg(target_arch = "aarch64")]
        pub(crate) const CREATION: [c_long; 2] = [198, 197];

        /// Conexión y transporte: `connect`, `accept`, `sendto`, `recvfrom`,
        /// `sendmsg`, `recvmsg`, `bind`, `listen`, `accept4`, `recvmmsg` y
        /// `sendmmsg`. Los deniega con EACCES. `getsockname`, `getpeername`,
        /// `setsockopt`, `getsockopt` y `shutdown` quedan fuera a propósito:
        /// sin socket no hacen nada, y el filtro mínimo deja menos sitio para
        /// romper a una biblioteca que nunca abre uno.
        #[cfg(target_arch = "x86_64")]
        pub(crate) const CONNECTION: [c_long; 11] = [
            42, 43, 44, 45, 46, 47, 49, 50, 288, 299, 307,
        ];
        #[cfg(target_arch = "aarch64")]
        pub(crate) const CONNECTION: [c_long; 11] = [
            203, 202, 206, 207, 211, 212, 200, 201, 242, 250, 269,
        ];
    }

    /// Una instrucción de BPF clásico, el formato que acepta
    /// `prctl(PR_SET_SECCOMP, SECCOMP_MODE_FILTER)`.
    #[cfg(any(target_arch = "x86_64", target_arch = "aarch64"))]
    #[repr(C)]
    #[derive(Clone, Copy, Debug)]
    pub(super) struct SockFilter {
        pub(super) code: u16,
        pub(super) jt: u8,
        pub(super) jf: u8,
        pub(super) k: u32,
    }

    #[cfg(any(target_arch = "x86_64", target_arch = "aarch64"))]
    #[repr(C)]
    struct SockFProg {
        len: u16,
        filter: *mut SockFilter,
    }

    /// BPF_LD | BPF_W | BPF_ABS: carga una palabra de 32 bits del área de
    /// `seccomp_data`.
    #[cfg(any(target_arch = "x86_64", target_arch = "aarch64"))]
    pub(super) const BPF_LD_W_ABS: u16 = 0x20;
    /// BPF_JMP | BPF_JEQ | BPF_K.
    #[cfg(any(target_arch = "x86_64", target_arch = "aarch64"))]
    pub(super) const BPF_JMP_JEQ_K: u16 = 0x15;
    /// BPF_RET | BPF_K.
    #[cfg(any(target_arch = "x86_64", target_arch = "aarch64"))]
    pub(super) const BPF_RET_K: u16 = 0x06;
    /// `offsetof(struct seccomp_data, nr)`: el número de llamada está en el
    /// offset 0, igual en las arquitecturas soportadas.
    #[cfg(any(target_arch = "x86_64", target_arch = "aarch64"))]
    const SECCOMP_DATA_NR: u32 = 0;

    /// El filtro clásico BPF: deniega las llamadas de creación de sockets con
    /// EAFNOSUPPORT y las de conexión con EACCES, y permite todo lo demás.
    /// Los saltos son relativos a la instrucción siguiente, así que los
    /// objetivos se parchean después de colocar los dos `RET` de error.
    #[cfg(any(target_arch = "x86_64", target_arch = "aarch64"))]
    pub(super) fn network_filter(creation: &[c_long], connection: &[c_long]) -> Vec<SockFilter> {
        let mut program = Vec::with_capacity(creation.len() + connection.len() + 4);
        program.push(SockFilter {
            code: BPF_LD_W_ABS,
            jt: 0,
            jf: 0,
            k: SECCOMP_DATA_NR,
        });
        for number in creation.iter().chain(connection.iter()) {
            program.push(SockFilter {
                code: BPF_JMP_JEQ_K,
                jt: 0,
                jf: 0,
                k: *number as u32,
            });
        }
        program.push(SockFilter {
            code: BPF_RET_K,
            jt: 0,
            jf: 0,
            k: SECCOMP_RET_ALLOW,
        });
        let errno_af = program.len();
        program.push(SockFilter {
            code: BPF_RET_K,
            jt: 0,
            jf: 0,
            k: SECCOMP_RET_ERRNO | (EAFNOSUPPORT & SECCOMP_RET_DATA),
        });
        program.push(SockFilter {
            code: BPF_RET_K,
            jt: 0,
            jf: 0,
            k: SECCOMP_RET_ERRNO | (EACCES & SECCOMP_RET_DATA),
        });
        let errno_access = program.len() - 1;
        let creation_end = creation.len();
        let connection_end = creation_end + connection.len();
        for (index, instruction) in program.iter_mut().enumerate().skip(1) {
            if instruction.code != BPF_JMP_JEQ_K {
                continue;
            }
            let target = if index <= creation_end {
                errno_af
            } else {
                debug_assert!(index <= connection_end);
                errno_access
            };
            instruction.jt = (target - index - 1) as u8;
        }
        program
    }

    /// Instala el filtro de red con `prctl(PR_SET_SECCOMP,
    /// SECCOMP_MODE_FILTER)`. El bit `PR_SET_NO_NEW_PRIVS` tiene que estar
    /// puesto: el confinamiento de archivos ya lo puso y se repone aquí para
    /// que el filtro no dependa del orden.
    #[cfg(any(target_arch = "x86_64", target_arch = "aarch64"))]
    pub(super) fn apply_network() -> Result<(), String> {
        let result = unsafe {
            syscall(
                SYS_PRCTL,
                PR_SET_NO_NEW_PRIVS,
                1 as c_long,
                0 as c_long,
                0 as c_long,
                0 as c_long,
            )
        };
        if result < 0 {
            return Err(format!(
                "sandbox: prctl(PR_SET_NO_NEW_PRIVS) failed: {}",
                std::io::Error::last_os_error()
            ));
        }
        let mut program = network_filter(
            &socket_numbers::CREATION,
            &socket_numbers::CONNECTION,
        );
        let prog = SockFProg {
            len: program.len() as u16,
            filter: program.as_mut_ptr(),
        };
        let result = unsafe {
            syscall(
                SYS_PRCTL,
                PR_SET_SECCOMP,
                SECCOMP_MODE_FILTER,
                &prog as *const SockFProg as *const c_void,
                0 as c_long,
                0 as c_long,
            )
        };
        if result < 0 {
            return Err(format!(
                "sandbox: prctl(PR_SET_SECCOMP) refused the network filter: {}",
                std::io::Error::last_os_error()
            ));
        }
        Ok(())
    }

    /// Sin la tabla de números de esta arquitectura no hay filtro que
    /// instalar: declarar soporte sería fingir, así que el pedido de sandbox
    /// falla cerrado.
    #[cfg(all(target_os = "linux", not(any(target_arch = "x86_64", target_arch = "aarch64"))))]
    pub(super) fn apply_network() -> Result<(), String> {
        Err(
            "sandbox: the seccomp network filter is not implemented for this architecture; \
             refusing to run unsandboxed while claiming a sandbox"
                .to_string(),
        )
    }

    /// Sondeo honesto del soporte de seccomp: `PR_GET_SECCOMP` devuelve el
    /// modo del proceso (0 sin filtro) cuando el kernel tiene CONFIG_SECCOMP
    /// y EINVAL cuando no lo tiene.
    pub(super) fn probe_network_supported() -> bool {
        let result = unsafe {
            syscall(
                SYS_PRCTL,
                PR_GET_SECCOMP,
                0 as c_long,
                0 as c_long,
                0 as c_long,
                0 as c_long,
            )
        };
        result >= 0
    }

    fn restrict_self(ruleset: &File) -> Result<(), String> {
        // Los cinco argumentos de prctl importan: un variadic con menos deja
        // un registro sin inicializar y el kernel responde EINVAL.
        let result = unsafe {
            syscall(
                SYS_PRCTL,
                PR_SET_NO_NEW_PRIVS,
                1 as c_long,
                0 as c_long,
                0 as c_long,
                0 as c_long,
            )
        };
        if result < 0 {
            return Err(format!(
                "sandbox: prctl(PR_SET_NO_NEW_PRIVS) failed: {}",
                std::io::Error::last_os_error()
            ));
        }
        // landlock_restrict_self(ruleset_fd, 0)
        let result = unsafe {
            syscall(
                SYS_LANDLOCK_RESTRICT_SELF,
                ruleset.as_raw_fd(),
                0u32,
            )
        };
        if result < 0 {
            return Err(format!(
                "sandbox: landlock_restrict_self failed: {}",
                std::io::Error::last_os_error()
            ));
        }
        Ok(())
    }

    /// Aplica el confinamiento: ruleset, reglas, `NO_NEW_PRIVS` y
    /// `restrict_self`, en ese orden. Los fd se abren antes de restringir,
    /// porque después el propio proceso no podría abrirlos.
    pub(super) fn apply(root: &Path) -> Result<SandboxStatus, String> {
        let (supported, abi) = probe();
        if !supported {
            let detail = match probe_abi_raw() {
                Err(error) => error.to_string(),
                Ok(abi) => format!(
                    "the kernel reports ABI {abi}, which this build does not handle"
                ),
            };
            return Err(format!(
                "sandbox: Landlock is not available on this kernel ({detail}); \
                 refusing to run unsandboxed while claiming a sandbox"
            ));
        }
        let abi = abi.expect("supported means an ABI version");
        let canonical = std::fs::canonicalize(root).map_err(|error| {
            format!(
                "sandbox: cannot resolve the sandbox root {}: {error}",
                root.display()
            )
        })?;
        let ruleset = ruleset_fd(abi)?;
        let mut keep = Vec::new();
        add_beneath(&ruleset, &canonical, ROOT_ACCESS, &mut keep)?;
        for path in font_paths() {
            add_beneath(&ruleset, &path, READ_ACCESS, &mut keep)?;
        }
        for path in library_paths() {
            add_beneath(&ruleset, &path, LIB_ACCESS, &mut keep)?;
        }
        add_beneath(
            &ruleset,
            Path::new("/etc/ld.so.cache"),
            READ_FILE_ONLY,
            &mut keep,
        )?;
        restrict_self(&ruleset)?;
        // La mitad de red se instala después del confinamiento de archivos y
        // antes de leer nada: el filtro es irremovible y se hereda por los
        // hijos, y no hay ninguno en el camino de ipc.
        apply_network()?;
        Ok(SandboxStatus {
            requested: true,
            active: true,
            supported: true,
            mechanism: Some("landlock"),
            abi: Some(abi),
            root: Some(canonical.display().to_string()),
            network_requested: true,
            network_active: true,
            network_mechanism: Some("seccomp"),
        })
    }
}

#[cfg(target_os = "linux")]
fn sandbox_apply(root: &Path) -> Result<SandboxStatus, String> {
    linux::apply(root)
}

#[cfg(target_os = "linux")]
fn probe() -> (bool, Option<u32>) {
    linux::probe()
}

#[cfg(all(target_os = "linux", any(target_arch = "x86_64", target_arch = "aarch64")))]
fn probe_network_supported() -> bool {
    linux::probe_network_supported()
}

/// Sin la tabla de números de esta arquitectura no hay filtro que instalar:
/// declarar soporte sería fingir, así que la mitad de red se declara no
/// soportada y `apply` falla cerrado si se la pide.
#[cfg(all(target_os = "linux", not(any(target_arch = "x86_64", target_arch = "aarch64"))))]
fn probe_network_supported() -> bool {
    false
}

#[cfg(not(target_os = "linux"))]
fn probe() -> (bool, Option<u32>) {
    (false, None)
}

#[cfg(not(target_os = "linux"))]
fn probe_network_supported() -> bool {
    false
}

#[cfg(not(target_os = "linux"))]
fn sandbox_apply(_root: &Path) -> Result<SandboxStatus, String> {
    Err(
        "sandbox: --sandbox-root requires Linux with Landlock; this platform does not \
         support it, and the renderer refuses to run unsandboxed while claiming a sandbox"
            .to_string(),
    )
}

#[cfg(all(test, target_os = "linux"))]
mod tests {
    use super::linux::handled_access_fs;
    use super::linux::{
        network_filter, socket_numbers, BASE_ACCESS_FS, IOCTL_DEV, REFER, TRUNCATE,
        BPF_JMP_JEQ_K, BPF_LD_W_ABS, BPF_RET_K, EACCES, EAFNOSUPPORT, SECCOMP_RET_ALLOW,
        SECCOMP_RET_ERRNO,
    };

    #[test]
    fn the_network_filter_returns_the_documented_errors() {
        let program =
            network_filter(&socket_numbers::CREATION, &socket_numbers::CONNECTION);
        // Carga del número de llamada, un salto por syscall, y tres salidas:
        // allow, EAFNOSUPPORT y EACCES.
        assert_eq!(
            program.len(),
            1 + socket_numbers::CREATION.len() + socket_numbers::CONNECTION.len() + 3
        );
        assert_eq!(program[0].code, BPF_LD_W_ABS);
        assert_eq!(program[0].k, 0, "seccomp_data.nr está en el offset 0");
        for instruction in &program[1..program.len() - 3] {
            assert_eq!(instruction.code, BPF_JMP_JEQ_K);
        }
        assert_eq!(program[program.len() - 3].code, BPF_RET_K);
        assert_eq!(program[program.len() - 3].k, SECCOMP_RET_ALLOW);
        assert_eq!(program[program.len() - 2].code, BPF_RET_K);
        assert_eq!(
            program[program.len() - 2].k,
            SECCOMP_RET_ERRNO | EAFNOSUPPORT,
            "la creación de sockets responde EAFNOSUPPORT"
        );
        assert_eq!(program[program.len() - 1].code, BPF_RET_K);
        assert_eq!(
            program[program.len() - 1].k,
            SECCOMP_RET_ERRNO | EACCES,
            "las llamadas de conexión responden EACCES"
        );
        // Los saltos del grupo de creación apuntan al RET de EAFNOSUPPORT y
        // los del grupo de conexión al de EACCES; el offset es relativo a la
        // instrucción siguiente.
        let creation_end = socket_numbers::CREATION.len();
        let connection_end = creation_end + socket_numbers::CONNECTION.len();
        for (index, instruction) in program.iter().enumerate().skip(1) {
            if index > connection_end {
                break;
            }
            let target = index + 1 + instruction.jt as usize;
            let expected = if index <= creation_end {
                program.len() - 2
            } else {
                program.len() - 1
            };
            assert_eq!(target, expected, "salto {index} contra {instruction:?}");
        }
    }

    #[test]
    fn the_handled_set_covers_every_access_the_abi_supports() {
        assert_eq!(handled_access_fs(1), BASE_ACCESS_FS);
        assert_eq!(handled_access_fs(2), BASE_ACCESS_FS | REFER);
        assert_eq!(handled_access_fs(3), BASE_ACCESS_FS | REFER | TRUNCATE);
        assert_eq!(
            handled_access_fs(4),
            BASE_ACCESS_FS | REFER | TRUNCATE | IOCTL_DEV
        );
        assert_eq!(
            handled_access_fs(10),
            BASE_ACCESS_FS | REFER | TRUNCATE | IOCTL_DEV,
            "the filesystem bits stop growing after ABI 4"
        );
    }
}
