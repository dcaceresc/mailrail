package renderclient

// SandboxReport informa del confinamiento del sistema de archivos y de la red
// del proceso renderizador: lo que se pidió, lo que el renderizador declara
// soportar y lo que el kernel confirmó. Es la cara de `--sandbox-root`
// (Landlock para los archivos y seccomp para la red, solo Linux;
// docs/renderer/security-validation.md §5.3) mirada desde el cliente.
type SandboxReport struct {
	// Requested indica que el cliente pidió un sandbox con SandboxRoot.
	Requested bool
	// Supported es lo que el renderizador declaró en initialize
	// (features.sandbox.supported): su kernel tiene la ABI de Landlock.
	// Cero cuando ninguna sesión llegó a arrancar.
	Supported bool
	// Mechanism es el mecanismo declarado, "landlock" cuando hay soporte.
	Mechanism string
	// ABIVersion es la versión de la ABI de Landlock del kernel del
	// renderizador. Cero cuando se desconoce.
	ABIVersion int
	// Active indica que la sesión en marcha confirmó el confinamiento: el
	// renderizador arrancó con --sandbox-root y el kernel aplicó el ruleset.
	Active bool
	// Root es la raíz canónica que el renderizador confirmó.
	Root string
	// NetworkActive indica que la sesión en marcha confirmó también la mitad
	// de red: el renderizador instaló el filtro seccomp que deniega crear y
	// conectar sockets. Solo puede ser verdadero junto con Active.
	NetworkActive bool
	// NetworkMechanism es el mecanismo de red declarado, "seccomp" cuando hay
	// soporte. Vacío cuando el renderizador no lo declara.
	NetworkMechanism string
	// Unavailable explica por qué no hay confinamiento: no se pidió, el
	// renderizador no lo declara, la mitad de red no se confirmó o ninguna
	// sesión lo confirmó todavía. Vacío cuando Active es verdadero.
	Unavailable string
}

// sandboxFeature es features.sandbox en la respuesta de initialize del
// renderizador. Ninguna caja es un supuesto: el cliente exige la confirmación
// de la sesión arrancada con la bandera antes de servir un documento.
type sandboxFeature struct {
	Requested  bool   `json:"requested"`
	Active     bool   `json:"active"`
	Supported  bool   `json:"supported"`
	Mechanism  string `json:"mechanism"`
	ABIVersion int    `json:"abi"`
	Root       string `json:"root"`
	// La mitad de red del mismo sandbox. Un renderizador que no la declara
	// (uno anterior a seccomp) la deja a cero, y el cliente la trata como
	// no confirmada.
	NetworkActive    bool   `json:"network_active"`
	NetworkMechanism string `json:"network_mechanism"`
}

// Sandbox informa del confinamiento del proceso renderizador en marcha,
// consultado a la sesión y no devuelto de una petición. Sin proceso en marcha
// informa lo declarado por la última sesión que llegó a arrancar; con ninguna
// informa solo la política del cliente.
func (c *Client) Sandbox() SandboxReport {
	c.mu.Lock()
	defer c.mu.Unlock()
	report := SandboxReport{Requested: c.SandboxRoot != "", Root: c.SandboxRoot}
	feature := c.lastSandbox
	if c.conn != nil {
		feature = c.conn.sandbox
	}
	if feature == nil {
		if !report.Requested {
			report.Unavailable = "the sandbox was not requested: set SandboxRoot to opt in"
			return report
		}
		report.Unavailable = "no renderer session has started, so nothing has confirmed the sandbox yet"
		return report
	}
	report.Supported = feature.Supported
	report.Mechanism = feature.Mechanism
	report.ABIVersion = feature.ABIVersion
	report.NetworkMechanism = feature.NetworkMechanism
	report.Root = feature.Root
	if feature.Active && report.Requested {
		if feature.NetworkActive {
			report.Active = true
			report.NetworkActive = true
			report.Root = feature.Root
			return report
		}
		report.Unavailable = "the renderer session did not confirm the network part of the sandbox (seccomp)"
		return report
	}
	if !report.Requested {
		report.Unavailable = "the sandbox was not requested: set SandboxRoot to opt in"
		return report
	}
	if !feature.Supported {
		report.Unavailable = "the renderer does not advertise the landlock mechanism"
		return report
	}
	report.Unavailable = "the renderer session did not confirm the sandbox"
	return report
}
