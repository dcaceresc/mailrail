# Mailrail workspace, account navigation, and session cache
Keep the terminal workspace visible during connection and preserve Gmail reads in the current process.
Gmail remains read-only; no new providers or persistent email storage are included.

## Specs

- S1: “si el usuario conecta y acepta la aplicacion se queda unos momentos entre que se carga al ui y se luego se carga los correos se debe mostrar la ui primero y mostrar un modal de connect”
- S2: “si el usuario conecta y ve los correos y luego hace esc y vueve otra vez y ocupo la sesion guardada se vuelven a cargar los correos los correos se deberian guardar en cache para no volver a hacer lo que se habia hecho”
- S3: “deberia ser parecido a la intefaz de sqlterm que si no hay nada se muestre un modal para conectarse”
- S4: “si esta en un panel se haga foco se marque y con tab vaya cambiando pero tambien haya un control especifico para ir a un panel por ejemplo ir al panel para cambiar de cuenta”
- S5: “ahi deberia estar el nombre de la aplicacion y al lado el correo seleccionado en la barra gmail inbox es donde debe aparecer donde dice inbox el nombre del correo y abajo el inbox si se ingresar varios correos del mismo provedor en este caso gmail”

## Tasks

- T1 [S1–S3] Connect overlay, early sign-in transition, and bounded in-memory message reuse. Route: parent. Commit: pending.
- T2 [S4–S5] Visible pane focus, keyboard jumps, and provider/account/Inbox hierarchy. Route: parent. Commit: pending (earlier staged work preserved).
- T3 [S1–S2] Independent cache isolation review. Blocked: unavailable reviewer credentials and package-local review binary.

## Log

- T1: Bubble Tea tests passed for the connection modal, workspace before provider reads finish, cached re-entry, hidden cached data while disconnected, and in-flight page continuation. Explicit reauthorization replaces the old account cache in the synthetic test.
- T2: keyboard focus and account hierarchy verified. Inspected ANSI screenshots; full Go suite, TUI race detector, vet, and public CLI checks passed after final polish. No real Gmail account used.

- L1: “cosas que mejorar ahora si el usuario conecta y acepta la aplicacion se queda unos momentos entre que se carga al ui y se luego se carga los correos se debe mostrar la ui primero y mostrar un modal de connect, ademas si el usuario conecta y ve los correos y luego hace esc y vueve otra vez y ocupo la sesion guardada se vuelven a cargar los correos los correos se deberian guardar en cache para no volver a hacer lo que se habia hecho , la interfaz de inicio Mailrail — Gmail read-only

Read mail, never send or edit.
> Connect Gmail
  Use saved session
Connect opens your browser.

↑/↓ Tab · Enter · Ctrl+C quit deberia desapacere deberia ser parecido a la intefaz de sqlterm que si no hay nada se muestre un modal para conectarse la vista de los paneles tambien deberia ser el misma funcionalidad donde si esta en un panel se haga foco se marque y con tab vaya cambiando pero tambien haya un control especifico para ir a un panel por ejemplo ir al panel para cambiar de cuenta, parace que me exprese mal ahora aparece gmail flecha abajo nombre@gmail ahi deberia estar el nombre de la aplicacion y al lado el correo seleccionado en la barra gmail inbox es donde debe aparecer donde dice inbox el nombre del correo y abajo el inbox si se ingresar varios correos del mismo provedor en este caso gmail”
