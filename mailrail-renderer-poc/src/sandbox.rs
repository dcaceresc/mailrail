//! Confinamiento del sistema de archivos del propio proceso con Landlock.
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
//! Falla cerrado: si el kernel no puede aplicar el *ruleset* —kernel antiguo,
//! Landlock deshabilitado, ruta de la raíz inexistente— el proceso termina con
//! el código de salida 3 y un mensaje claro, y nunca sigue sin confinamiento
//! fingiendo que hay sandbox.
//!
//! La implementación usa las llamadas al sistema de `libc` (ya enlazada, sin
//! crates nuevos): `landlock_create_ruleset`, `landlock_add_rule`,
//! `landlock_restrict_self` y `prctl(PR_SET_NO_NEW_PRIVS)`. Solo Linux; en
//! cualquier otra plataforma `apply` devuelve un error y el proceso no arranca.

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
    }
}

/// Aplica el confinamiento con la raíz pedida. Después de devolver `Ok`, el
/// kernel deniega todo acceso al sistema de archivos que no esté en las reglas.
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
        Ok(SandboxStatus {
            requested: true,
            active: true,
            supported: true,
            mechanism: Some("landlock"),
            abi: Some(abi),
            root: Some(canonical.display().to_string()),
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

#[cfg(not(target_os = "linux"))]
fn probe() -> (bool, Option<u32>) {
    (false, None)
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
    use super::linux::{BASE_ACCESS_FS, IOCTL_DEV, REFER, TRUNCATE};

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
