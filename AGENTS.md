# Instrucciones para agentes

## Idioma

- Escribe el título y el cuerpo de los commits en español. Escribe también en español el título y la descripción de los pull requests y los comentarios nuevos o modificados del código.
- Mantén en inglés los identificadores, nombres de archivos, rutas, APIs, pruebas y mensajes técnicos. La regla para comentarios no implica traducir la interfaz. Conserva las traducciones existentes cuando las haya.

## Organización de commits

- Separa los commits por funcionalidad. Incluye en el mismo commit la implementación, sus pruebas y su documentación.
- Conserva los cambios ajenos y no los mezcles con el trabajo solicitado.
- Sigue [Conventional Commits](https://www.conventionalcommits.org/). Usa tipos en inglés (`feat`, `fix`, `refactor`, `docs`, `style`, `test`, `perf`, `build`, `ci`, `chore`, `revert`) y un alcance cuando corresponda.
- Escribe un título conciso, sin punto final y con un verbo en infinitivo. Incluye siempre un cuerpo descriptivo, separado por una línea en blanco, que explique qué cambió y por qué.
- Si rompes un contrato existente, añade `!` al encabezado y el pie `BREAKING CHANGE:` con la explicación en español.

```text
feat(gmail): agregar el inicio de sesión

Integrar OAuth de solo lectura y guardar la sesión en el llavero del
sistema para evitar credenciales en archivos del proyecto.
```

## Estructura de Mailrail

- `main.go`: entrada de la TUI y de los comandos explícitos.
- `internal/tui`: interfaz de terminal; `internal/google`, `internal/googleauth` e `internal/googlecmd`: integración con Google.
- `internal/credentials`: llavero del sistema, separado de la configuración del cliente OAuth.
- `README.md` y `PLAN.md`: uso y hoja de ruta. `odd/tasks`: seguimiento del trabajo y evidencia.

## Reglas de trabajo

- No añadas dependencias sin necesidad demostrable. Conserva el comportamiento de los comandos existentes salvo petición explícita.
- No incluyas credenciales reales, archivos OAuth descargados ni tokens de sesión en Git, registros, artefactos de pruebas o documentación. Usa datos sintéticos para pruebas.
- Antes de abrir una autorización real o ampliar permisos, verifica qué proveedor y alcance necesita la funcionalidad. Mantén las pruebas sin cuentas reales separadas de la validación con el proveedor.
