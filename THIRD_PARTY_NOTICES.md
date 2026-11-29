# Third-party notices / Avisos de terceros

## Animated banners / Banners animados

`assets/banner.svg` and `assets/banner.es.svg` adapt the original HiveScope banner
by RubioKo, copyright 2026, under the MIT License. Their background gradients,
wordmark treatment and animated network motif are adapted for the current design.
The complete MIT notice is preserved in [LICENSES/MIT-banner.txt](LICENSES/MIT-banner.txt).
Both adapted banners remain MIT-licensed. Other new project material is
AGPL-3.0-only unless a file explicitly states otherwise.

`assets/banner.svg` y `assets/banner.es.svg` adaptan el banner original de HiveScope
de RubioKo, copyright 2026, bajo licencia MIT. Sus degradados, tratamiento del
nombre y motivo de red animada se adaptaron al diseño actual. El aviso MIT completo
se conserva en [LICENSES/MIT-banner.txt](LICENSES/MIT-banner.txt).
Ambos banners adaptados mantienen la licencia MIT. El resto del material nuevo
utiliza AGPL-3.0-only salvo indicación expresa en un archivo.

## README illustrations / Ilustraciones de los README

The four concept illustrations in `assets/story/` were created with OpenAI ImageGen
for HiveScope. The device screens adapt the seven-cell motif and wordmark from
RubioKo's banner. [Original MIT notice](LICENSES/MIT-banner.txt)

Las cuatro ilustraciones conceptuales de `assets/story/` se crearon con OpenAI
ImageGen para HiveScope. Las pantallas adaptan el motivo de siete celdas y el nombre
del proyecto tal como aparecen en el banner de RubioKo. [Aviso MIT original](LICENSES/MIT-banner.txt)

## Recovery package reader / Lector del paquete de recuperación

The reader imports `filippo.io/edwards25519` v1.2.0 to validate the public keys
in a recovery package. The module carries the BSD-3-Clause license and the
copyright notice of The Go Authors (2009). [Module source and license](https://github.com/FiloSottile/edwards25519/blob/v1.2.0/LICENSE)

El lector utiliza el módulo `filippo.io/edwards25519` v1.2.0 para validar las
claves públicas del paquete de recuperación. El módulo conserva la licencia
BSD-3-Clause y el aviso de copyright de The Go Authors (2009). [Fuente y licencia del módulo](https://github.com/FiloSottile/edwards25519/blob/v1.2.0/LICENSE)

## Interactive terminal / Terminal interactiva

The recovery command uses `golang.org/x/term` v0.48.0 for terminal mode
control during hidden passphrase entry. Copyright 2009 The Go Authors, BSD-3-Clause.
[Module license](https://github.com/golang/term/blob/v0.48.0/LICENSE)

El comando de recuperación utiliza `golang.org/x/term` v0.48.0 para controlar
el modo de la terminal durante la entrada oculta de la contraseña. Copyright
2009 The Go Authors, BSD-3-Clause. [Licencia del módulo](https://github.com/golang/term/blob/v0.48.0/LICENSE)

## Provider authentication / Autenticación del proveedor

The client uses go-libp2p for the authenticated connection, go-multiaddr for
the endpoint and go-multistream for storage protocol negotiation. Their MIT
license notices are linked below. go-libp2p uses go-yamux for multiplexing
under MPL-2.0.

El cliente usa go-libp2p para la conexión autenticada, go-multiaddr para la
dirección de red y go-multistream para negociar el protocolo de almacenamiento.
Sus avisos de licencia MIT se enlazan a continuación. go-libp2p utiliza
go-yamux para multiplexar los flujos, bajo la licencia MPL-2.0.

- [go-libp2p v0.52.0](https://github.com/libp2p/go-libp2p/blob/v0.52.0/LICENSE)
- [go-multiaddr v0.16.1](https://github.com/multiformats/go-multiaddr/blob/v0.16.1/LICENSE)
- [go-multistream v0.6.1](https://github.com/multiformats/go-multistream/blob/v0.6.1/LICENSE)
- [go-yamux v5.1.0](https://github.com/libp2p/go-yamux/blob/v5.1.0/LICENSE)

## Grant persistence / Persistencia de permisos

The Linux grant store links to the system SQLite 3 library through cgo.
The SQLite authors dedicated the core library to the public domain.
[SQLite copyright](https://www.sqlite.org/copyright.html)

El almacén de permisos en Linux se enlaza con la biblioteca SQLite 3 del
sistema mediante cgo. Los autores de SQLite dedicaron su biblioteca principal
al dominio público. [Declaración de SQLite](https://www.sqlite.org/copyright.html)

## Linux provider keyring / Llavero del proveedor Linux

The Linux provider links to the system libsecret library through cgo to read
its identity from the operator's login keyring. GNOME distributes libsecret
under LGPL-2.1-or-later. [GNOME libsecret](https://gnome.pages.gitlab.gnome.org/libsecret/)

El proveedor Linux se enlaza con la biblioteca libsecret del sistema mediante
cgo para leer su identidad desde el llavero de inicio de sesión del operador.
GNOME distribuye libsecret bajo LGPL-2.1-or-later. [GNOME libsecret](https://gnome.pages.gitlab.gnome.org/libsecret/)

## ECC reference / Referencia a ECC

[ECC](https://github.com/affaan-m/ECC) is an external, MIT-licensed reference for
optional assistant workflows. No ECC code, skills, hooks or rule text are bundled.
HiveScope's instructions are original. An ECC installation remains subject to its
own license and terms.

[ECC](https://github.com/affaan-m/ECC) es una referencia externa con licencia MIT
para flujos opcionales con asistentes. No se incluyen código, habilidades, hooks
ni textos de reglas de ECC. Las instrucciones de HiveScope son originales. Una
instalación de ECC sigue su propia licencia y condiciones.
