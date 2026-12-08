<!-- docs-pair: readiness; revision: 46 -->

[English](../en/readiness.md) | [Español](readiness.md) | [Índice](README.md)

# Diseño y criterios de aceptación del primer prototipo

La computadora de Ana ha dejado de encender. ¿Puede recuperar un archivo en
otro equipo con solo su paquete de recuperación, su contraseña y el proveedor
que guarda la copia cifrada? ¿Puede ese mismo proveedor rechazar el mismo
paquete después de confirmar una revocación y reiniciarse? Estos dos resultados
definen el primer prototipo de escritorio.

**Resultados actuales.** Las pruebas locales cubren los formatos de recuperación
y el guardado de archivos verificados. Las pruebas TCP en la interfaz de bucle
local comprueban la identidad del proveedor y las firmas de un solo uso para
leer por separado el catálogo y su objeto cifrado. En Linux también se comprueba
la identidad del proveedor en equipos virtuales aislados. Las pruebas de
reinicio cubren una revocación confirmada y otra interrumpida que el
propietario reenvía. Los ensayos de subida comprueban que perder la respuesta a
una reserva deja un solo cargo de espacio y que, tras un corte en el envío del
catálogo, el proveedor conserva el objeto ya recibido. Si se pierde la respuesta
de publicación, el ensayo reabre el proveedor, reintenta y comprueba el recibo
firmado original, el cargo único y los bytes recuperados. El archivo vacío y el
que supera el primer bloque de 4 MiB también pasan por la subida, la confirmación,
la reapertura del proveedor y la recuperación en el destino elegido. Un ensayo
en Linux repite ambos casos con usuarios distintos después de cerrar el proceso
del propietario. Tras la revocación y el reinicio del proveedor, el mismo
reemplazo conserva la copia recuperada y recibe cero bytes tanto del catálogo
como del objeto en las nuevas lecturas. Recuperar el archivo en otra
computadora física sigue siendo parte del ensayo en red local.
[Ejecutar el ensayo de recuperación y revocación en una LAN física](physical-lan-trial.md)

## Dar de alta al propietario en Linux

En cada equipo Linux, compila desde la raíz del repositorio con Go 1.26 o
posterior, cgo, un compilador de C, `pkg-config` y los archivos de desarrollo
de SQLite 3 y libsecret. En cada equipo usa su propia cuenta y desbloquea en
esa sesión de escritorio el llavero de inicio de GNOME cifrado con contraseña.

```sh
CGO_ENABLED=1 go build -mod=readonly -o hivescope ./cmd/hivescope
```

En el equipo del propietario, elige una ruta de perfil nueva dentro de un
directorio que te pertenezca y que solo tú puedas modificar. El ejemplo empieza
el 1 de enero de 2027 y vence al inicio del 1 de febrero. Sustituye las dos
fechas por las de inicio y vencimiento acordadas con el proveedor en UTC.

```sh
./hivescope init-owner --profile "$HOME/hivescope-owner" \
  --start 2027-01-01T00:00:00Z --expiry 2027-02-01T00:00:00Z
```

Conserva `owner.json` en el perfil como registro original del acuerdo.
Entrega al proveedor una copia de `$HOME/hivescope-owner/enrollment.json`
por un canal de confianza fuera de la red. Comunícale las huellas completas
de autoridad y de subida que muestra el comando para que compruebe las claves.
El llavero conserva las dos claves privadas y un resumen de los siete campos
públicos originales. El acuerdo sigue **pendiente**. Si se interrumpe el alta,
conserva el directorio provisional y reintenta con el mismo perfil y fechas.

## Dar de alta un proveedor Linux

Obtén del dueño de la carpeta el archivo público del acuerdo por un canal de
confianza fuera de la red. Compara las huellas de las claves de la autoridad
y del dispositivo de subida con las que muestran sus equipos de origen. Usa
la ruta directa a un archivo JSON regular de hasta 4.096 bytes que contenga
exactamente estos siete campos.

| Campos | Valores del acuerdo |
| --- | --- |
| `version` | Número JSON `1`. |
| `authority_key`, `uploader_key` | Dos claves públicas Ed25519 distintas, cada una con 64 caracteres hexadecimales en minúsculas. |
| `folder_id`, `agreement_id` | Los identificadores originales de 16 bytes, cada uno con 32 caracteres hexadecimales en minúsculas. |
| `start`, `expiry` | Fechas acordadas en UTC, en formato RFC 3339 con sufijo `Z`. El vencimiento debe ser posterior al inicio. |

Elige una ruta nueva para el perfil dentro de un directorio que te pertenezca
y que solo tú puedas modificar. En este ejemplo se usa tu directorio personal.

```sh
./hivescope init-provider --profile "$HOME/hivescope-provider" --enrollment enrollment.json
```

Si el alta termina correctamente, verás `Provider initialized.` y la huella
SHA-256 de los bytes de la clave pública. Entrega al propietario una copia de
`$HOME/hivescope-provider/provider.json` por el canal de confianza fuera de la red.
La clave privada del proveedor queda en el llavero. El almacén SQLite recién
creado está vacío y carece de permisos de lectura. Sigue pendiente el comando
para hacer la copia de seguridad de un archivo del usuario.
[Alta y custodia de claves](identity-custody.md)

HiveScope prepara el almacén en un directorio privado `.hivescope-init-*` junto
a la ruta elegida. Publica el perfil completo en esa ruta tras confirmar la
entrada en el llavero. Si el resultado es incierto, deja el directorio
pendiente en su lugar y reintenta con las mismas rutas de perfil y de
inscripción. HiveScope puede completar el alta si verifica el almacén y la
clave originales. Si falla la verificación, el perfil queda fuera de línea.
Usa `serve` para reabrir un perfil ya preparado.

## Confirmar al proveedor en el equipo del propietario

Usa para el perfil del propietario un sistema de archivos local de Linux con
archivos temporales sin nombre (`O_TMPFILE`) y sincronización de directorios.
HiveScope utiliza estas funciones y `/proc/self/fd` para guardar completa la
confirmación y conservar cualquier acuerdo previo.

Obtén los 64 dígitos hexadecimales que figuran tras `Provider key SHA-256:`
directamente de la terminal del proveedor o pídele al operador que te los lea
por una llamada cuya autenticidad puedas verificar de forma independiente.
Si extrajeras la huella esperada del archivo devuelto, una clave sustituida
podría validarse a sí misma. En la terminal del propietario, ejecuta la
primera línea, introduce la huella de confianza y pulsa Intro. Ejecuta el
segundo comando con la ruta del archivo recibido.

```sh
read -r PROVIDER_FINGERPRINT
./hivescope confirm-owner --profile "$HOME/hivescope-owner" \
  --provider provider.json --fingerprint "$PROVIDER_FINGERPRINT"
```

`Agreement confirmed.` indica que la clave del proveedor coincide con la
huella, que los siete campos coinciden con los acordados y que el llavero del
propietario los ha verificado. El perfil privado contiene ahora `confirmed.json`
con la clave del proveedor y el identificador del almacén. Una discrepancia
deja el acuerdo pendiente. Si se interrumpe la operación, reintenta con los
mismos datos. Repetir una confirmación idéntica conserva el registro. Otro
proveedor o almacén no puede sustituir al primero. Este paso local establece
la identidad del proveedor para el trabajo posterior. Emitir un permiso de
lectura, exportar la copia de la autoridad (`HSAB`) y guardar un archivo del
usuario son operaciones independientes del alta.

## Emitir el primer permiso de lectura

Inicia `hivescope serve` en el equipo del proveedor confirmado. En el equipo
Linux del propietario original, desbloquea el llavero de inicio de sesión de
GNOME. Usa el perfil que contiene los archivos `owner.json` y `confirmed.json`
del acuerdo y la dirección del proveedor en la red local.

```sh
./hivescope grant-read --profile "$HOME/hivescope-owner" --provider 192.168.1.20:4001
```

El comando crea una clave de firma de recuperación en el llavero del
propietario. La autoridad de la carpeta firma el permiso de generación 1 que
autoriza a esa clave a leer el catálogo y los objetos cifrados confirmados del
acuerdo. Antes de abrir una conexión, HiveScope guarda el registro firmado en
`$HOME/hivescope-owner/first-read.grant`. Conserva ese archivo como constancia
del permiso emitido. Contiene la clave pública y la firma de la autoridad. La
semilla de recuperación queda en el llavero.

`Read grant confirmed.` indica que el proveedor verificado confirmó el SHA-256
de esos 198 bytes exactos. Si la conexión se corta antes de la confirmación,
conserva el perfil y repite el mismo comando. Es posible que el proveedor ya
haya guardado el permiso. Puede confirmar un reintento idéntico. Si informa
de un registro en conflicto o de una generación posterior, compara los
registros firmados de ambas partes para reconciliar su estado. Este comando
siempre utiliza la generación 1.
[Formato del permiso y custodia de claves](identity-custody.md#emitir-el-primer-permiso-de-lectura-en-linux)

## Guardar un archivo y exportar su paquete de recuperación

En el equipo Linux del proveedor, abre el almacén registrado con una cuota de
espacio físico. El ejemplo permite 96 MiB. Para modificar la cuota de un
proveedor en marcha, detenlo y reinícialo con el mismo perfil.

```sh
./hivescope serve --profile "$HOME/hivescope-provider" --listen 192.168.1.20:4001 --upload-quota-mib 96
```

La cuota se aplica al almacén de este proveedor dedicado, a su acuerdo y al
dispositivo autorizado para subir archivos. Incluye la asignación física del
sistema de archivos, los datos temporales y los metadatos. El proveedor deja
otros 64 MiB libres en disco y admite hasta 64 solicitudes de subida retenidas.
El operador elige la cuota en cada arranque. Con cero o sin indicar la cuota,
atiende lecturas y cambios de permiso firmados.

Tras confirmar el primer permiso de lectura, desbloquea el llavero GNOME del
propietario original. Elige un archivo regular de hasta 64 MiB. También se
admiten archivos vacíos. El prototipo prepara una única copia inmutable por perfil.

```sh
./hivescope backup --profile "$HOME/hivescope-owner" --source lecture.wav --provider 192.168.1.20:4001
```

El propietario cifra el archivo y firma su catálogo cifrado, que identifica la
versión guardada y el localizador del objeto. El directorio privado
`first-snapshot` del perfil conserva los datos cifrados y el manifiesto de
subida antes de cualquier solicitud de red. `Snapshot stored.` indica que el
propietario verificó y guardó el recibo del proveedor para ambos elementos.

Si se interrumpe el envío o su confirmación, conserva ese directorio y
reintenta desde el mismo perfil. La solicitud y los datos cifrados guardados
siguen disponibles aunque se haya editado o eliminado el archivo original.

```sh
./hivescope backup --profile "$HOME/hivescope-owner" --provider 192.168.1.20:4001 --resume
```

Con la copia confirmada, elige un nombre de salida nuevo en una carpeta
privada existente. La dirección que indiques será la que use el equipo de
reemplazo para conectarse al proveedor.

```sh
mkdir -m 700 "$HOME/hivescope-recovery"
./hivescope export-recovery --profile "$HOME/hivescope-owner" --provider 192.168.1.20:4001 \
  --output "$HOME/hivescope-recovery/snapshot.hsrp"
```

Introduce dos veces la contraseña del paquete. La terminal oculta ambas
entradas. Guarda por separado el archivo HSRP de 255 bytes y su contraseña
en lugares accesibles si pierdes tu equipo. En el equipo de reemplazo,
`recover` autentica el catálogo, localiza el objeto de esa versión y verifica
el archivo entero antes de guardarlo en el destino elegido.
[Ejecutar el comando de recuperación](#ejecutar-el-comando-de-recuperación)

## Recuperar la administración

Tras confirmar el acuerdo, elige un nombre de archivo nuevo en un directorio
privado de tu cuenta Linux. Desbloquea el llavero del propietario original y
ejecuta estos comandos.

```sh
mkdir -m 700 "$HOME/hivescope-backups"
./hivescope export-authority --profile "$HOME/hivescope-owner" \
  --output "$HOME/hivescope-backups/authority.hsab"
```

Introduce dos veces una contraseña robusta y distinta. La terminal oculta lo
que escribes. Guarda la copia cifrada fuera de línea y la contraseña por
separado. Conserva una copia independiente y de confianza de
`$HOME/hivescope-owner/confirmed.json`. Cada vez que firmes un cambio de
permiso, guarda sus bytes exactos antes de enviarlo al proveedor.

En la nueva cuenta o computadora Linux, desbloquea su llavero de GNOME. Lleva
la copia cifrada y el acuerdo público de confianza a ese equipo e indica sus
rutas. Elige un perfil nuevo bajo un directorio que solo tú puedas modificar.

```sh
./hivescope restore-authority --backup authority.hsab --agreement confirmed.json \
  --profile "$HOME/hivescope-admin"
```

La restauración se ejecuta sin conexión. Comprueba la contraseña, el alcance
y la clave pública de la autoridad antes de crear el perfil. La clave
restaurada permite firmar una revocación. Para recuperar el contenido de un
archivo hace falta el paquete de lectura independiente. Mantén un único perfil
activo para emitir cambios administrativos.

### Exportar el registro firmado del proveedor en Linux

Detén `serve` y espera a que termine. Desde la cuenta del proveedor, indica
el perfil usado en el alta y un nombre de archivo nuevo en un directorio
privado fuera de `store/`. El comando necesita acceso exclusivo al almacén.
Se ejecuta localmente y puede verificar la firma de la autoridad de la carpeta
sin desbloquear el llavero de inicio de sesión.

```sh
mkdir -m 700 "$HOME/hivescope-grant-export"
./hivescope export-grant --profile "$HOME/hivescope-provider" \
  --output "$HOME/hivescope-grant-export/provider.grant"
```

El archivo contiene los 198 bytes exactos del registro firmado. Si el destino
ya existe, se conserva. Elige un nombre nuevo para otra exportación.

- `Provider grant exported.` indica que el almacén verificó el registro
  asentado. Puede corresponder a un permiso o a una revocación ya completada.
  El acceso de lectura sigue sujeto a los plazos del acuerdo.
- `Pending revocation exported.` indica que una interrupción dejó una
  revocación firmada pendiente de completar. Se exportan sus bytes incluso
  si SQLite conserva el permiso activo anterior. Las lecturas siguen
  bloqueadas y la confirmación sigue pendiente.

Entrega el archivo exportado a la cuenta de administración restaurada por un
canal de confianza. Cuando termina el comando, libera el almacén. Inicia
`serve` con el mismo perfil para que la cuenta de administración pueda enviar
la revocación.

### Enviar o reintentar la revocación

El propietario aporta el permiso firmado más reciente, incluso si espera
confirmación. Si solo ha emitido el primer permiso de lectura, el archivo
es `first-read.grant`. Guárdalo en el equipo de administración como
`owner.grant`, junto al `provider.grant` exportado por separado. Usa la
dirección en la LAN del proveedor del acuerdo.

```sh
./hivescope revoke-access --profile "$HOME/hivescope-admin" --provider 192.168.1.20:4001 \
  --owner-grant owner.grant --provider-grant provider.grant
```

`revoke-access` puede reenviar la revocación pendiente exacta con los registros
firmados. `Revocation confirmed.` indica que el proveedor verificado confirmó
el resumen de los bytes exactos de la revocación final. Si se perdió la
respuesta, reintenta desde el mismo perfil con los mismos registros. El lector
conserva las copias que ya había recuperado.
[Diseño de la recuperación administrativa](identity-custody.md#recuperar-la-administración-desde-la-cli-de-linux)

## Iniciar el proveedor ya preparado

En cada arranque usa la misma cuenta Linux, el llavero desbloqueado y el mismo
directorio de perfil. Indica la dirección IPv4 y el puerto TCP del proveedor
en la red local. El equipo de reemplazo necesitará esa misma dirección y
puerto en su paquete de recuperación.

```sh
./hivescope serve --profile "$HOME/hivescope-provider" --listen 192.168.1.20:4001
```

Espera el mensaje `Provider ready.` y deja el comando en ejecución mientras el
otro equipo recupera el archivo. Pulsa Ctrl+C para detenerlo. El proveedor
entrega los elementos confirmados a los lectores autorizados y acepta cambios
de permiso firmados por la autoridad de la carpeta, incluida la revocación.
Esta configuración predeterminada rechaza las subidas. Para aceptar archivos
del dispositivo autorizado, elige una cuota positiva con `--upload-quota-mib`
como se indica en el procedimiento de copia. Si el llavero se bloquea o deja de estar
disponible, desbloquéalo localmente antes de volver a ejecutar el comando.

### Qué contiene el perfil preparado

El directorio indicado en `--profile` contiene el almacén existente `store/` y
el archivo de configuración `provider.json`. Los directorios privados y el
archivo pertenecen a la cuenta del proveedor. Usa permisos `0700` en los
directorios y `0600` en `provider.json`. El lector admite un archivo regular de
hasta 4.096 bytes con un único enlace y exactamente los siguientes campos.
Sus valores deben coincidir con los de la configuración original.

| Campo | Valor |
| --- | --- |
| `version` | Número JSON `1`. |
| `store_id` | Identificador original del almacén de 32 bytes en 64 caracteres hexadecimales en minúsculas. |
| `provider_key`, `authority_key`, `uploader_key` | Tres claves públicas Ed25519 distintas, de 32 bytes cada una. Cada clave ocupa 64 caracteres hexadecimales en minúsculas. |
| `folder_id`, `agreement_id` | Cada identificador de 16 bytes ocupa 32 caracteres hexadecimales en minúsculas. |
| `start`, `expiry` | Fechas UTC en formato RFC 3339 con sufijo `Z`. Conserva las fechas originales y sus fracciones de segundo. |

La identidad privada del proveedor reside en la colección del servicio de
secretos de GNOME `/org/freedesktop/secrets/collection/login`. Al preparar
esta colección, asígnale una contraseña no vacía. El comando contrasta la
identidad con `provider_key`. El equipo de reemplazo solo necesita el paquete
de recuperación y su contraseña. [Custodia y atributos del llavero](identity-custody.md)

## Ejecutar el comando de recuperación

En el equipo de reemplazo, ten a mano el paquete `.hsrp` de la copia y su
contraseña. El proveedor debe tener el catálogo firmado y el objeto cifrado,
aceptar el permiso de lectura del paquete y estar accesible en la dirección
IPv4 y el puerto TCP que figuran en él. El cliente comprueba la clave pública
del proveedor antes de solicitar los datos. El ensayo automatizado prepara
el proveedor y crea un paquete sintético.
[Reproducir el ensayo en red local virtual](#recuperar-después-de-cerrar-el-proceso-del-propietario)

Desde la raíz del repositorio, compila el cliente con Go 1.26 o posterior.
Indica la ruta de tu paquete y un nombre nuevo en una carpeta privada. Elige
una ruta cuyos directorios otros usuarios no puedan mover ni sustituir.
En Linux, elige un sistema de archivos local que admita cambios de nombre
atómicos y la sincronización de directorios. La carpeta debe pertenecerte y dar
acceso solo a tu cuenta. Para crear una carpeta nueva para este ejemplo, usa
`mkdir -m 700 restored`.

```sh
CGO_ENABLED=0 go build -mod=readonly -o hivescope ./cmd/hivescope
./hivescope recover --package "snapshot.hsrp" --destination "restored/lecture.wav"
```

En Windows, usa PowerShell y elige una carpeta privada existente en tu perfil de
usuario, en un volumen NTFS local. Sus permisos pueden incluir tu cuenta, SYSTEM
y el grupo de administradores. El ejemplo utiliza la carpeta `HiveScope-Restored`.

```powershell
go build -mod=readonly -o hivescope.exe ./cmd/hivescope
.\hivescope.exe recover --package "snapshot.hsrp" --destination "$env:USERPROFILE\HiveScope-Restored\lecture.wav"
```

Escribe la contraseña cuando te la pida la terminal interactiva. Los caracteres
permanecen ocultos. Una vez abierto el paquete, el cliente genera una identidad
de dispositivo en memoria y acredita su permiso para cada lectura. Si el
comando termina con éxito, el archivo verificado ya está guardado. Si el nombre
elegido existe, elige otro y vuelve a intentarlo. Un permiso revocado detiene
la descarga.

Si HiveScope indica que el guardado es incierto, conserva el paquete, el archivo
de destino y el directorio privado `.hivescope-restore-*` indicado en el
mensaje. Es posible que el archivo completo ya esté en el destino. Usa
`hivescope verify-save` para compararlo con la misma versión.
[Comprobación de un guardado incierto](#comprobar-un-guardado-incierto-tras-reiniciar)

## Alcance y contratos

Se usará un perfil de propietario, un proveedor con dirección IPv4/TCP conocida
y un perfil de reemplazo limpio con identidad de dispositivo nueva. Aislar los
perfiles para que el reemplazo carezca de acceso a la base original, el almacén
de claves original, el archivo fuente, los datos cifrados en caché y el respaldo
administrativo. El proveedor guarda un objeto cifrado completo y su catálogo
cifrado y firmado. Un único proveedor puede desconectarse, perder su disco o
devolver una versión antigua. Ana necesita una copia independiente de todo
archivo valioso durante el ensayo.

| Decisión | Dónde consultar el contrato |
| --- | --- |
| ¿Quién puede escribir, recuperar o revocar? | La configuración de la LAN fija las identidades de los pares y la autoridad de la carpeta. El permiso de lectura tiene generación y alcance limitados. El propietario guarda por separado el respaldo administrativo. [Identidad y custodia de claves](identity-custody.md) |
| ¿Qué lleva consigo el equipo de reemplazo? | Un paquete de 255 bytes protegido por contraseña identifica la instantánea, el proveedor y los secretos de lectura. Cada lectura del catálogo o del objeto exige una prueba nueva. [Formato de recuperación y firmas de referencia](recovery-format.md) |
| ¿Qué bytes pertenecen al archivo? | El catálogo autenticado proporciona el localizador, la clave de versión, la longitud y el resumen esperados del objeto. Un archivo temporal privado conserva el contenido verificado hasta publicarlo en el destino. [Formato de archivo y catálogo](file-catalog.md) |
| ¿Qué intercambian los equipos? | El protocolo versionado para la LAN define mensajes acotados, plazos, autenticación, cambios de permisos y errores. [Protocolo de red local](lan-protocol.md) |
| ¿Cuándo se puede confirmar la subida? | Una sola reserva cubre ambos elementos cifrados. El cliente contrasta el recibo firmado por el proveedor con su manifiesto local. Repetir la solicitud devuelve el resultado registrado. [Confirmación de subida](upload-confirmation.md) |
| ¿Qué debe sobrevivir a un reinicio? | El proveedor de referencia ordena la sincronización de archivos y directorios, la transacción de SQLite, la confirmación y la limpieza. La reserva física cubre temporales y metadatos. [Persistencia del proveedor e interrupciones](provider-persistence.md) |

## Recorrido de una recuperación

1. **Ofrecer espacio.** El operador elige un volumen local, el límite de disco
   y la disponibilidad del proveedor. En la LAN controlada se configura el
   acuerdo y se comprueban por separado las huellas de las claves públicas.
   Se activa el permiso de recuperación del dueño. El futuro descubrimiento
   comunitario podrá mantener esta separación entre escritura y lectura.
   [Ofrecer mi equipo](resource-offers.md)
2. **Guardar una versión.** Empezar con el archivo sintético `hive.txt`. El
   equipo del dueño cifra el objeto y el catálogo, registra la solicitud y
   reserva espacio para ambos. Si la respuesta se pierde, Ana ve **pendiente
   de confirmación** y su equipo consulta la misma solicitud. Solo muestra
   **subida confirmada** tras verificar y guardar el recibo. Los cinco bytes
   originales dan 21 bytes de objeto y 250 de catálogo, más el espacio que
   necesite el disco para guardarlos.
3. **Prepararse para perder el equipo.** Exportar explícitamente el paquete
   de recuperación de esa versión. Guardar el paquete y la contraseña por
   separado. Apagar el perfil original. Quien ejecute el ensayo conservará
   los bytes de referencia fuera del perfil de reemplazo.
4. **Recuperar.** Elegir en el equipo limpio el paquete y un destino local.
   Desbloquearlo localmente, autenticar al proveedor fijado y demostrar el
   permiso vigente en dos lecturas, una del catálogo y otra del objeto. Verificar
   catálogo, bloques, longitud y resumen antes de publicar el archivo en el
   destino elegido. Mostrar **recuperado** tras completar la publicación.
   Comparar el resultado con la referencia independiente.
5. **Ejercer la revocación.** Tras comprobar que los bytes coinciden, mantener
   abierto el mismo lector. Firmar la revocación con la autoridad de la carpeta, esperar la confirmación
   persistente del proveedor, reiniciarlo y desbloquear su perfil. Reconectar
   con el proveedor autenticado. Para cada localizador, obtener un reto nuevo
   y firmarlo correctamente con la clave antigua. Ambas lecturas deben devolver
   `DENIED` y cero bytes de contenido. Quien recibió bytes antes de la revocación
   conserva su copia.

## Registro de aceptación de la primera implementación

Todos los ensayos usan datos sintéticos. Los identificadores permiten asociar
cada resultado con la versión que lo produjo. En el commit `990e836`,
M1-01 pasó en memoria con la muestra de cinco bytes y Go 1.27.4 sobre Windows
amd64. Las pruebas de M1-04 descritas más adelante cubren el rechazo del
paquete y la discrepancia de identidad del proveedor en la misma dirección y
puerto. La prueba en una LAN física aún requiere otra computadora como reemplazo.

| ID | Ensayo | Evidencia que registrar |
| --- | --- | --- |
| M1-01 | Antes de usar la red, comparar con una implementación local el paquete, los mensajes firmados de lectura, el catálogo, el objeto y el recibo publicados. | Las longitudes, los resúmenes y la verificación de firmas coinciden con las referencias. Un bloque sustituido falla la verificación. |
| M1-02 | Usar el paquete activo de generación 7 tras perder el perfil original. Repetir con un archivo vacío y uno de 4 MiB + 1 byte. | El reemplazo recibe los dos elementos y recupera exactamente los bytes previstos. El archivo vacío también autentica su único bloque. |
| M1-03 | Confirmar la revocación de generación 8, reiniciar al proveedor y desbloquearlo. Probar ambos localizadores por separado con retos nuevos correctamente firmados. Por separado, repetir un reto ya consumido. | El proveedor autenticado devuelve expresamente `DENIED` y cero bytes para ambas lecturas con el permiso antiguo. Repetir un reto no autoriza otra lectura. El archivo de cinco bytes que ya existía en destino permanece intacto. |
| M1-04 | Probar una contraseña errónea, un paquete dañado y un equipo que presenta otra clave de proveedor. | El fallo de autenticación del paquete termina localmente. Una identidad distinta detiene la operación antes del reto de lectura. Se conserva el destino. |
| M1-05 | Cortar la conexión a mitad de un elemento. En otro ensayo, perder la respuesta posterior a la confirmación en disco. Reintentar con la solicitud original y con el manifiesto cambiado. | Un elemento incompleto se reenvía desde el byte cero. La solicitud confirmada devuelve el mismo recibo, dos localizadores y un único cargo. El cambio de manifiesto devuelve conflicto. |
| M1-06 | Enviar dos solicitudes distintas del equipo autorizado a subir, hacerlas competir por el último espacio, pausar nuevas ofertas, cancelar una reserva y dejar vencer otra. | Como máximo una reserva obtiene ese espacio. El estado se conserva al reintentar. El espacio ocupado sigue contabilizado hasta que la limpieza sea persistente. |
| M1-07 | Interrumpir antes y después de cada punto de publicación definido en el contrato de persistencia. En una copia desechable, eliminar o dañar un archivo confirmado. | Tras cada reinicio coinciden visibilidad, cuota y recibo con lo previsto. Una copia confirmada que sufrió daños figura como inaccesible. Registrar por separado las interrupciones del proceso y la pérdida de alimentación del almacenamiento. |
| M1-08 | Probar una lectura fuera de alcance, una trama excesiva, un objeto truncado y un volumen de destino lleno. | El par aplica sus límites. Si la verificación falla, el contenido parcial queda fuera del destino. Registrar el resumen del archivo de destino conservado. |
| M1-09 | Bloquear el almacén de claves del sistema, reiniciar al proveedor y restaurar el respaldo administrativo independiente en un perfil del dueño aislado. | El bloqueo impide usar las claves de las que depende cada operación. Tras el desbloqueo se conservan identidad y generación máxima aceptada. La autoridad restaurada puede firmar un cambio. El paquete de recuperación de archivos por sí solo carece de ese permiso. |
| M1-10 | Llevar el reloj del proveedor al vencimiento del acuerdo y al final de la gracia de lectura. Probar por separado la desconexión del único proveedor. | Las escrituras nuevas cesan al vencer el acuerdo. Durante la gracia, el lector autorizado recupera el archivo confirmado. Al cierre, el proveedor devuelve cero bytes de contenido del catálogo y del objeto. Un fallo de conexión deja la recuperación sin confirmar. |

Por ejecución, registrar ID del caso, commit, sistema operativo, sistema de
archivos, muestra, estado inicial, punto de interrupción, resultado esperado,
resultado observado y estado (aprobado, fallido o sin ejecutar). Contar bytes
de contenido y reservas confirmadas cuando sean el criterio que se comprueba.
Usar identificadores sintéticos en los informes. Las contraseñas, claves,
exportaciones, rutas privadas y registros identificativos quedan fuera de la
evidencia. Una lectura correcta comprueba una sola versión. Repetir en cada
plataforma antes de anunciar compatibilidad.

### Vencimiento del acuerdo y gracia de lectura (M1-10)

En Linux, ejecuta `bash scripts/test-recovery-processes.sh`. El caso `expiry`
parte de una copia confirmada antes del vencimiento. Usa el mismo acuerdo y
el mismo permiso de lectura vigente durante todo el ensayo. El binario de
pruebas del proveedor controla el reloj del acuerdo. Las operaciones de red
utilizan el reloj real.

1. Detén el único proveedor e intenta recuperar el archivo en un destino
   nuevo. El cliente debe informar de un problema de conexión y dejar el
   destino sin crear.
2. En el instante exacto de vencimiento en UTC, solicita una nueva reserva de
   escritura con suficiente espacio libre. El proveedor debe rechazarla. En
   ese mismo instante, recupera el archivo confirmado con `hivescope recover`
   y compáralo byte por byte con el original.
3. Un segundo antes de que terminen los siete días de gracia de lectura,
   repite la recuperación con el mismo paquete. Los bytes recuperados deben
   seguir coincidiendo con el original.
4. Sin salir de ese último segundo de gracia, adelanta solo la hora UTC
   de prueba del proveedor hasta una hora después del cierre. Mantén el tiempo
   monotónico en su última lectura válida. Solicita el catálogo y el objeto
   ya localizado por conexiones autenticadas independientes. Cada solicitud
   debe recibir `UNAVAILABLE` y cero bytes de contenido. El acuerdo debe
   seguir abierto y el espacio contabilizado debe mantenerse.
5. Corrige la hora al último segundo de gracia. Recupera el archivo en un
   destino nuevo con el mismo paquete, permiso e identidad de dispositivo.
   Compara el resultado byte por byte con la referencia independiente.
6. Cuando se cumplan exactamente 168 horas desde el vencimiento, solicita por
   separado el catálogo y el objeto ya localizado. El proveedor autenticado
   debe denegar ambas lecturas con cero bytes de contenido. El archivo
   recuperado debe seguir intacto.
7. Espera a que termine el proceso del proveedor. Inicia otro en la misma
   dirección, con la misma identidad y el mismo almacén. Antes de abrirlo,
   ajusta el reloj de prueba al último segundo de gracia. Mantén el lector
   en ejecución con su paquete original y el localizador de objeto que ya
   verificó. Tanto la nueva solicitud del catálogo como la del archivo deben
   recibir una respuesta autenticada `DENIED` con cero bytes de contenido.
   Al terminar, compara de nuevo la copia local con el original.

Solo una respuesta del proveedor autenticado demuestra que rechazó la lectura
al cerrarse el acuerdo. En el primer paso, el fallo de conexión deja sin
determinar el estado de la copia remota.
[Reloj del proveedor y vencimiento](provider-persistence.md#qué-reloj-decide-el-vencimiento)

### Dos reservas simultáneas para el último espacio (M1-06, D3)

Ejecuta `bash scripts/test-recovery-processes.sh` en Linux. El equipo
autorizado para subir envía dos solicitudes `RESERVE` simultáneas por
conexiones autenticadas independientes. Los manifiestos solicitan el mismo
espacio y usan identificadores de solicitud y localizadores distintos.
La cuota de bytes del anfitrión alcanza para una sola de las dos solicitudes.
El límite de cantidad de solicitudes admite ambas.

Una sola solicitud debe recibir un `STATE` pendiente con la máscara de
elementos preparados a cero. La otra debe recibir `CAPACITY`. El equipo
inicia un `PUT` con la reserva ganadora y espera el `READY` del proveedor
autenticado antes de enviar el objeto de 32 MiB. Retiene `END` mientras
el ensayo comprueba que los 32 MiB están en el archivo privado sin nombre
del proveedor, en su volumen ext4 de 96 MiB. Otro archivo consume el espacio
restante hasta que el sistema devuelve `ENOSPC` al intentar asignar más.
Entonces el equipo envía `END`. El proveedor debe responder `CAPACITY`
sin emitir recibo.

Reinicia al proveedor con el mismo almacén y consulta ambos identificadores
con `STATUS`. La ganadora debe conservar su vencimiento original y su máscara
a cero. El identificador rechazado debe devolver el estado `00` (desconocido).
Un `FINALIZE` de la reserva ganadora debe seguir devolviendo el estado
pendiente sin recibo. Antes del `PUT` fallido y después del reinicio, el
proveedor debe registrar una sola reserva con la misma cantidad de bytes
reservados y cero bytes contabilizados como almacenados.

Al cerrar el archivo que llenó el volumen, se libera espacio para el
reintento. Con la reserva ganadora y su manifiesto original, reenvía el
mismo objeto cifrado desde el byte cero y sube después su catálogo. La
máscara de elementos preparados debe pasar a `02` tras el objeto y a `03`
tras el catálogo. Todo el espacio sigue reservado hasta `FINALIZE`.
Verifica el recibo firmado con la clave del proveedor y el manifiesto
original. Repite `FINALIZE` y compara los dos recibos byte por byte.
Deben ser idénticos. Después de cada respuesta, el proveedor debe contar
el cargo original una sola vez como espacio almacenado, con cero bytes
reservados.

Cuando el proveedor confirme el permiso de lectura firmado por el propietario,
detén el proceso del propietario y reinicia al proveedor por segunda vez en el
mismo volumen ext4. En un perfil nuevo del equipo de reemplazo, coloca solo el
paquete de recuperación cifrado de la copia ganadora. Introduce la contraseña
en `hivescope recover`, que debe leer el catálogo y el objeto por la LAN
virtual. El observador compara el archivo recuperado byte por byte con su
referencia privada de 33.554.304 bytes aleatorios. Tras las lecturas, el
proveedor debe seguir registrando un solo cargo almacenado y cero bytes reservados.

### Reducir la cuota del proveedor con una reserva pendiente (D6)

Ejecuta `bash scripts/test-recovery-processes.sh` en Linux. En este ensayo de
LAN virtual, el equipo de origen sube la copia cifrada de un archivo de
4 MiB + 1 byte y su catálogo bajo una misma reserva. El proveedor reabre el
mismo almacén con una cuota física de 1 MiB en lugar de los 64 MiB iniciales.
Ese límite queda por debajo del espacio reservado.

1. Envía `FINALIZE`. El proveedor debe responder `CAPACITY` sin emitir un
   recibo. `STATUS` debe seguir mostrando ambos elementos preparados (máscara
   `03`) con el plazo original. Todo el espacio debe seguir reservado.
2. Restablece la cuota original antes de que venza la reserva. Reintenta
   `FINALIZE` con la misma reserva sin volver a subir los elementos. El equipo
   de origen debe verificar el recibo firmado y recibir los mismos bytes en
   otro reintento. El proveedor debe contabilizar una sola vez el espacio
   almacenado y liberar el cargo de la reserva. [Persistencia del proveedor, caso D6](provider-persistence.md)

## Cómo reproducir los resultados locales

En Linux, con cgo y la biblioteca SQLite del sistema, ejecuta
`go test -mod=readonly -count=1 -run '^TestLostReservationReplyKeepsOneCharge$' ./internal/conformance`.
El equipo original solicita espacio para un objeto cifrado de 21 bytes y su
catálogo firmado de 250 bytes. La prueba corta la conexión una vez registrada
la reserva. Tras reabrir el almacén, el dispositivo autorizado consulta el
estado y reenvía el mismo manifiesto. El proveedor devuelve la reserva
pendiente con su plazo original y un solo cargo de espacio. El cliente debe
conservar el manifiesto, el ID de solicitud y los datos cifrados de origen
mientras espera la confirmación. [Prueba de reserva](../../internal/conformance/reserve_linux_test.go)

En la misma configuración Linux, ejecuta
`go test -mod=readonly -count=1 -run '^TestInterruptedCatalogPutKeepsStagedObject$' ./internal/conformance`.
El equipo de origen envía el objeto cifrado de 21 bytes, transmite 125 de los
250 bytes del catálogo y cierra el flujo. Al reabrir el almacén, `STATUS`
indica que solo el objeto está preparado (máscara `02`). Reintentar ese objeto
consume cero bytes del archivo de origen. Enviar el catálogo completo cambia
la máscara a `03` con la reserva y el vencimiento originales. En ese punto,
ambos localizadores siguen privados. [Prueba de PUT interrumpido](../../internal/conformance/put_linux_test.go)

En Linux con cgo, ejecuta
`go test -mod=readonly -count=1 -run '^TestClientCloseAfterPendingFinalize$' ./internal/conformance`.
El cliente envía `FINALIZE` después de subir solo el objeto cifrado. Recibe
la respuesta completa que indica que la reserva está pendiente y cierra la
conexión. En una conexión nueva, `STATUS` debe devolver la máscara `02` y el
plazo original de esa reserva. El proveedor debe conservar el objeto byte por
byte y mantener el mismo espacio reservado. El catálogo debe seguir ausente.
La prueba también verifica que el proveedor no haya firmado ningún recibo.

En Linux con cgo, ejecuta
`go test -mod=readonly -count=1 -run '^TestLostFinalizeReplyReturnsOriginalReceipt$' ./internal/conformance`.
La prueba corta la respuesta a `FINALIZE` después de convertir la reserva en
espacio almacenado. El propietario aún carece del recibo local. Tras reabrir el
proveedor, dos reintentos devuelven los mismos 132 bytes firmados y el propietario
los guarda. Una identidad de reemplazo con un permiso vigente lee ambos elementos
y recupera los cinco bytes originales. El ensayo cubre la pérdida de una respuesta
y la reapertura del almacén en un solo equipo. El corte eléctrico y la recuperación
en equipos físicos distintos quedan para el ensayo en red local. [Prueba de pérdida de la respuesta](../../internal/conformance/finalize_linux_test.go)

En Linux con cgo, ejecuta
`go test -mod=readonly -count=1 -run '^TestCancelAndFinalizeKeepOneOutcome$' ./internal/conformance`.
El dispositivo prepara ambos elementos y prueba los dos órdenes de `CANCEL` y
`FINALIZE`. Si gana la cancelación, el proveedor conserva el ID, libera el espacio
y deniega la lectura de ambos elementos. Si gana la publicación, el dispositivo
obtiene el recibo original y el equipo de reemplazo recupera los cinco bytes.
Tras reabrir el almacén, cada reintento debe conservar el resultado que ganó.
[Prueba de cancelación](../../internal/conformance/cancel_linux_test.go)

Desde la raíz del repositorio, con Go 1.26 o posterior, ejecutar una vez
`go mod download` y después `go test -mod=readonly -count=1 ./...`. Las
pruebas usan datos sintéticos. Tras preparar las dependencias,
también pasan con el proxy de módulos desactivado. Reproducen el paquete
de recuperación de 255 bytes, los cuatro ejemplos de lectura firmada, el
objeto de 21 bytes, el catálogo firmado de 250 bytes y el recibo de 132
bytes. El contenido recuperado es `48 69 76 65 0a`. La contraseña incorrecta,
el bloque sustituido, la firma de catálogo alterada y el recibo contrastado con
un manifiesto modificado fallan sus respectivas comprobaciones. [Objeto y catálogo](../../internal/conformance/snapshot_test.go) · [Recuperación y lecturas](../../internal/conformance/recovery_test.go) · [Recibo](../../internal/conformance/receipt_test.go)

La prueba de reinicio en Linux comprueba la parte de M1-03 relativa al
permiso. Compilar con cgo habilitado, un compilador de C y las cabeceras y
la biblioteca de la misma versión de SQLite del sistema, con soporte para
`SQLITE_OPEN_NOFOLLOW` (disponible desde SQLite 3.31.0).
[Notas de la versión de SQLite](https://www.sqlite.org/releaselog/3_31_0.html)

Para ejecutar solo este caso, usar
`go test -mod=readonly -count=1 -run '^TestAcknowledgedRevocationSurvivesRestart$' ./internal/conformance`.
Con el permiso de generación 7 activo, el cliente puede recuperar el archivo
de cinco bytes. El proveedor acepta la revocación de generación 8 firmada por
el propietario. Una vez que el cliente comprueba el resumen de la confirmación,
la prueba termina el proceso del proveedor y arranca otro con la misma identidad
y el mismo almacén. El equipo de reemplazo firma con la credencial antigua
un reto nuevo por cada elemento. Ambas solicitudes devuelven `DENIED` y cero
bytes del elemento. Reenviar la misma revocación devuelve el resumen original.
Reenviar el permiso anterior firmado devuelve `CONFLICT`. La prueba parte de
los elementos cifrados ya cargados. El ensayo completo en red local incluye
equipos físicos y el desbloqueo nativo del perfil. [Prueba de reinicio del proceso](../../internal/conformance/grant_restart_linux_test.go)

Para probar una revocación interrumpida, ejecutar
`go test -mod=readonly -count=1 -run '^TestInterruptedRevocationCanBeRetried$' ./internal/conformance`.
Este ensayo de bucle local interrumpe la escritura del archivo de
comprobación después de guardar la revocación en SQLite y termina el
proceso del proveedor antes de que el propietario reciba la confirmación.
Al reiniciar, el proveedor recibe primero pruebas de lectura nuevas firmadas
con la credencial antigua. Devuelve `DENIED` y cero bytes tanto para el
catálogo como para el objeto. El propietario reenvía la misma revocación
firmada y verifica el resumen de la confirmación. La prueba repite ambas
lecturas denegadas tras el reintento y después de otro reinicio.
[Persistencia de la revocación interrumpida](provider-persistence.md)

La función de Go `WithRecoveryPackage` autentica el paquete en el equipo y
comprueba sus campos antes de pasar el control al código de recuperación del
propietario. Con la contraseña correcta, la prueba local lee el catálogo firmado
y el objeto cifrado de un proveedor simulado en memoria y guarda los cinco bytes
de `hive.txt`. Una contraseña incorrecta y una etiqueta dañada producen el mismo
error de autenticación. En ambos casos la prueba registra cero lecturas del
proveedor y cero llamadas para guardar en el destino. Se conservan sus cinco
bytes originales, `keep\n`, y el directorio de estado sigue vacío. Esto comprueba
la autenticación local del paquete en M1-04. [Lector del paquete](../../internal/storageformat/recovery.go) · [Pruebas del inicio de la recuperación](../../internal/conformance/recovery_reader_test.go)

En la prueba de identidad de M1-04, dos proveedores con claves Ed25519
distintas se turnan en la misma dirección IPv4 de bucle local y el mismo
puerto TCP. El cliente desbloquea el mismo paquete de recuperación para
ambos intentos. El proveedor cuya clave figura en el paquete recibe una
solicitud `READ_BEGIN` para el catálogo y devuelve un reto en ese flujo.
El otro proveedor recibe un intento de negociación TLS y cero solicitudes
de catálogo. Con otro paquete que contiene su propia clave pública, este
segundo proveedor recibe una solicitud en esa misma dirección.
[Prueba de identidad del proveedor](../../internal/conformance/provider_identity_test.go)

El ensayo en Linux repite los tres casos con pilas de red independientes para
el cliente y los dos proveedores virtuales. Cada proveedor escucha en la dirección
de la muestra, `192.0.2.10:4001`. Al cambiar la ruta en el cliente, la siguiente
conexión con el paquete original llega al otro equipo. En el commit `5f41330`,
ambos proveedores registraron un intento TLS. A recibió una solicitud de catálogo
de 81 bytes. B recibió cero bytes de aplicación con el paquete de A y una solicitud
de 81 bytes con su propio paquete. El recuento incluye la cabecera de la trama. [Ejecución verificada](https://github.com/RubioKo/hivescope/actions/runs/44822400007/job/136586322550)

En Linux, con los módulos Go en caché, iproute2 y permiso para crear espacios de
nombres de red con sudo, ejecuta `bash scripts/test-provider-netns.sh` desde la raíz
del repositorio. [Prueba de red aislada](../../internal/conformance/provider_netns_linux_test.go) · [Script del ensayo](../../scripts/test-provider-netns.sh)

La prueba de autorización del catálogo usa las mismas identidades del proveedor
y del equipo de reemplazo en dos conexiones TCP de bucle local. El proveedor
conserva en memoria el permiso vigente y el catálogo cifrado y firmado. En la
primera conexión, el equipo de reemplazo firma el reto del proveedor. El permiso
autoriza la lectura y el equipo recibe los 250 bytes exactos del catálogo de
`hive.txt`. En la segunda conexión, el proveedor emite un reto nuevo para ese
mismo catálogo. Reenviar la primera firma de 64 bytes devuelve `DENIED` y
**cero bytes del catálogo**. La prueba cuenta por separado la trama de error
y los datos del catálogo. El cliente verifica el catálogo firmado en su equipo
para identificar el objeto cifrado que deberá solicitar después.
[Prueba de autorización del catálogo](../../internal/conformance/catalog_proof_test.go)

Para recuperar `hive.txt`, el cliente busca el localizador del objeto en el
catálogo verificado y vuelve a conectarse al proveedor cuya identidad figura
en el paquete. Reutilizar la firma del catálogo para leer el objeto devuelve
`DENIED` y **cero bytes del objeto**. Si firma un reto nuevo para el objeto
con el permiso vigente, recibe los 21 bytes cifrados. El lector local verifica
y entrega los cinco bytes originales, `48 69 76 65 0a`. La prueba de bucle
local también recupera `empty.bin` y `edge.bin` (4 MiB + 1 byte). El
proveedor parte de las muestras de prueba ya cargadas.
[Prueba de recuperación del objeto](../../internal/conformance/object_read_test.go)

El lector en Go verifica el catálogo firmado, autentica cada bloque cifrado
y comprueba la longitud total y el resumen SHA-256 del objeto. Guarda el
contenido descifrado en un archivo temporal dentro del directorio privado que
indica el cliente. Solo permite leer el objeto completo y verificado. Al cerrar
el lector se elimina su archivo temporal. [Lector de catálogo](../../internal/storageformat/catalog.go) · [Lector de objetos](../../internal/storageformat/object.go)

Las tres [muestras publicadas](file-catalog.md) se recuperan byte por byte sin
red. En `empty.bin` se autentica un bloque vacío. De `hive.txt` se recuperan
cinco bytes. De `edge.bin` se recuperan 4 MiB y un byte más en el segundo
bloque. Si ese bloque llega alterado o truncado, el cliente recibe un error
antes de poder leer el contenido. M1-02 aún requiere recuperar los archivos
por la LAN en un equipo de reemplazo con un perfil limpio.

### Subir y recuperar los dos archivos de prueba

En Linux con cgo y SQLite, ejecuta
`go test -mod=readonly -count=1 -v -run '^TestUploadAndRecoverBoundaryFiles$' ./internal/conformance`.
Cada caso empieza con un proveedor vacío. El propietario reserva espacio, sube el
objeto y el catálogo, verifica y guarda el recibo de 132 bytes y retira el archivo
de origen. Al reabrir el almacén, el proveedor devuelve el mismo recibo. El
dispositivo de reemplazo abre el paquete con su contraseña, se autentica con su
propia identidad y lee ambos elementos por TCP. `RecoverFileTo` publica el
archivo verificado en la ruta elegida y registra el intento de recuperación en
un directorio privado separado. Otro ensayo daña el último bloque cuando ya se
autorizó reemplazar el archivo. El destino conserva sus bytes originales y el
siguiente intento verificado los reemplaza. [Pruebas de guardado por red](../../internal/conformance/object_read_test.go)

| Archivo | Objeto cifrado | Resultado comprobado en disco |
| --- | ---: | --- |
| `empty.bin` | 16 bytes | El archivo de destino existe y contiene cero bytes. |
| `edge.bin` | 4.194.337 bytes | Coinciden los 4.194.305 bytes, incluido el último, que pertenece al segundo bloque. |

El ensayo genera los datos cifrados y el paquete sintético con herramientas de
prueba. El proveedor, el solicitante y el dispositivo de reemplazo se ejecutan
en un solo equipo. [Ensayo de subida y recuperación](../../internal/conformance/upload_recovery_linux_test.go)

### Recuperar después de cerrar el proceso del propietario

Ejecuta `bash scripts/test-recovery-processes.sh` en Linux con las dependencias
de Go en caché, cgo, los archivos de desarrollo de SQLite y libsecret,
`pkg-config`, `ip`, `setpriv`, Python 3, `dbus-run-session`,
`gnome-keyring-daemon`, `secret-tool` y `gdbus`. Inícialo como usuario
ordinario con acceso a sudo sin interacción.
El observador ejecuta al propietario, al proveedor y al reemplazo con tres
usuarios sin privilegios. El cliente y el proveedor utilizan direcciones IPv4
distintas en dos espacios de red conectados por un enlace Ethernet virtual.
Cada caso empieza con claves nuevas y un proveedor vacío. Cuando el propietario termina de subir
ambos elementos y guarda el recibo firmado, se cierran su proceso y el del
proveedor. Otro proceso del proveedor abre el mismo almacén.

En los casos del archivo vacío y del de varios bloques, el binario de pruebas
ejecuta el lector. El reemplazo arranca con un solo archivo, el paquete de recuperación
cifrado. Recibe la contraseña por la entrada estándar y genera su propia identidad de
dispositivo. El ensayo comprueba que el reemplazo tiene el acceso denegado al
archivo fuente y a las claves del propietario, a la configuración y la base de
datos del proveedor, y a la referencia y la contraseña guardadas por el
observador. Luego lee el catálogo y el objeto por TCP. Solo el observador
compara el resultado guardado con el original, byte por byte, para un archivo
vacío y otro de 4 MiB + 1 byte de datos aleatorios recién generados.

Después de esa primera comparación, el propietario firma una revocación de
generación 8. El caso del archivo vacío utiliza la autoridad original y el
del archivo de varios bloques, el perfil restaurado. El observador espera a que el propietario compruebe
que el proveedor confirmó ese registro exacto. Entonces reinicia el proveedor
con el mismo almacén. El reemplazo conserva en memoria su identidad, el paquete
de generación 7 desbloqueado y el catálogo verificado. Firma un reto nuevo para
el catálogo y otro para el objeto cuyo localizador ya conoce. Cada respuesta
debe contener únicamente la trama de error `DENIED` seguida del fin de la
transmisión, con cero bytes de contenido.

El reemplazo también reintenta la recuperación en el mismo destino con permiso
para sobrescribirlo. Comprueba que la solicitud fue denegada y que la ruta
sigue apuntando al mismo archivo. El observador vuelve a comparar la copia con
el original, incluido el último byte del segundo bloque. Todos los procesos
comparten un mismo núcleo de Linux. [Script del ensayo](../../scripts/test-recovery-processes.sh) · [Proceso de reemplazo](../../internal/conformance/isolated_recovery_linux_test.go)

En otro caso, el script ejecuta los comandos compilados `hivescope serve` y
`hivescope recover`, cada uno en un extremo del enlace Ethernet virtual. El
proveedor reabre el almacén preparado con su propio llavero de GNOME. El
cliente se ejecuta en una pseudoterminal. Prueba una contraseña incorrecta,
la cancelación con Ctrl+C y un destino existente. Comprueba que la contraseña
permanece oculta y que la terminal vuelve a mostrar los caracteres al terminar.
Con la contraseña correcta y un destino nuevo, deben coincidir los 4.194.305
bytes. Tras revocar el permiso y reiniciar el proveedor, una nueva recuperación
debe fallar y la copia guardada debe seguir intacta. El script bloquea el
llavero y comprueba que el proveedor se detenga y no pueda volver a arrancar
mientras siga bloqueado. Queda por probar la red local con dos equipos físicos.

El ensayo de alta ejecuta `init-provider` con el llavero bloqueado, lo
desbloquea y reintenta en la misma ruta. Comprueba la huella de la clave
pública y exige que falle un segundo intento de inicializar el perfil ya
publicado. Un equipo remoto verifica esa clave y envía una revocación firmada
de generación 8. El ensayo detiene `serve` y el proceso del llavero de GNOME
y vuelve a iniciarlos con la misma cuenta. Deben coincidir los bytes del
perfil y el dispositivo e inodo tanto del directorio del almacén como del
índice SQLite. El equipo remoto debe autenticar al mismo proveedor y recibir
un rechazo al presentar la generación 7.

El [ensayo de alta del propietario](../../scripts/test-owner-enrollment.py)
ejecuta los comandos de cada parte con perfiles y llaveros distintos. Cambia
un dígito de la huella, usa la identidad de un segundo proveedor y altera
el vencimiento. Cada caso debe dejar el acuerdo pendiente. La respuesta
correcta debe confirmarlo, un reintento idéntico debe conservar el registro y
un proveedor distinto debe recibir un rechazo si intenta sustituir al primero.

El ensayo del primer permiso ejecuta al propietario y al proveedor en cuentas
Linux separadas, con llaveros independientes. Comprueba que `first-read.grant`
ya está en disco antes de que el propietario se autentique con el proveedor.
Una vez que el proveedor guarda la generación 1, un intermediario de prueba
corta la conexión antes de que llegue la confirmación. El ensayo reinicia al
proveedor y vuelve a ejecutar `grant-read`. Para pasar, debe confirmarse el
registro original de 198 bytes, conservarse el mismo archivo local y quedar un
único registro de generación 1 en el proveedor.
[Ensayo del primer permiso](../../scripts/test-first-grant.py)

El ensayo de la CLI de copias elige un archivo sintético de 4 MiB + 1 byte.
Prepara la copia con el proveedor desconectado, modifica el archivo original
y reanuda la misma solicitud con las subidas habilitadas. El propietario y el
proveedor deben conservar el mismo manifiesto y recibo firmado. Tras reiniciar
al proveedor en modo de recuperación, otra cuenta Linux recibe el paquete
cifrado y la contraseña. El archivo recuperado debe coincidir byte por byte
con la referencia original del observador.
[Ensayo de la CLI de copias](../../scripts/test-snapshot-process.py)

Para comprobar la recuperación administrativa, el caso de varios bloques entrega
a una cuenta Linux nueva la copia cifrada de la autoridad, su contraseña, el
acuerdo confirmado por separado y ambos permisos firmados. Una contraseña
incorrecta o una carpeta distinta deben dejar intactos el perfil y el llavero.
La cuenta restaurada debe revocar el permiso vigente y recibir la confirmación.
Tras reiniciar al proveedor, el lector anterior debe recibir cero bytes del
catálogo y del objeto. Los 4.194.305 bytes recuperados previamente deben seguir
coincidiendo con el archivo de referencia.

El ensayo de la CLI en la LAN virtual interrumpe una revocación antes de la
confirmación, mientras SQLite conserva el permiso activo anterior. Con el
proveedor detenido, `export-grant` debe devolver los 198 bytes de la revocación
pendiente, idénticos a los que la cuenta de administración guardó antes del
envío. Esa cuenta usa el archivo exportado para reintentar. Tras la confirmación
y el reinicio, las solicitudes independientes del catálogo y del objeto deben
devolver `DENIED` y cero bytes de contenido cada una.
[Prueba de la autoridad](../../scripts/test-authority-process.py) · [Ejecución de los procesos](../../scripts/test-recovery-processes.sh)

### Guardar en el destino elegido

La API local de Go `SaveObject` guarda en directorios privados. En Linux
requiere un sistema de archivos local que admita el cambio de nombre y las
sincronizaciones indicadas. En Windows requiere NTFS local. El cliente elige
el destino independientemente del nombre que figura
en el catálogo. El modo de solo creación conserva cualquier archivo previo,
incluso uno creado mientras se verifica la copia. Reemplazarlo requiere una
elección expresa. El lector verifica el objeto en un temporal del directorio
de destino, sincroniza el archivo y lo publica mediante un único cambio de
nombre. [Pruebas del guardado local](../../internal/conformance/publication_test.go)

La prueba de interrupción detiene un proceso hijo después de sincronizar el
temporal verificado y justo antes de cambiarle el nombre. Al reabrir el destino
se recuperan exactamente los bytes del archivo anterior. Si el proceso termina
en ese punto, el temporal privado puede quedar en disco con el contenido en
claro. El ensayo comprueba la interrupción del proceso. Un corte de alimentación
requiere pruebas independientes en el sistema de archivos.
[Pruebas de interrupción y sincronización del directorio](../../internal/storageformat/publish_test.go)

Confirmar el guardado requiere sincronizar el directorio. La prueba local en
Windows con NTFS completó esa sincronización. [Sincronización de directorios en Linux](https://man7.org/linux/man-pages/man2/fsync.2.html) · [Sincronización del sistema de archivos en Windows](https://learn.microsoft.com/en-us/openspecs/windows_protocols/ms-fsa/0de7dc40-9627-437e-a4df-c4696cdc3d02)

### Comprobar un guardado incierto tras reiniciar

Al volver a abrir HiveScope, usa el paquete de recuperación original y la misma
ruta de destino que elegiste con `recover`. En `--state`, indica el directorio
exacto de ese intento, que está junto al archivo. Sustituye `EXAMPLE` por el
sufijo que figura en el mensaje de recuperación. Si el proceso terminó antes
de mostrar el nombre, busca `.hivescope-restore-*` junto al destino. Solo un
registro de esa ruta y esa versión firmada puede confirmar el guardado.
El proveedor debe estar accesible. Introduce la contraseña del paquete
cuando la terminal la solicite. Los caracteres permanecen ocultos.

```sh
./hivescope verify-save --package "snapshot.hsrp" --destination "restored/lecture.wav" \
  --state "restored/.hivescope-restore-EXAMPLE"
```

Para el ejemplo de Windows anterior, usa las rutas originales en PowerShell.

```powershell
.\hivescope.exe verify-save --package "snapshot.hsrp" --destination "$env:USERPROFILE\HiveScope-Restored\lecture.wav" --state "$env:USERPROFILE\HiveScope-Restored\.hivescope-restore-EXAMPLE"
```

El cliente autentica al proveedor, lee el catálogo firmado y solicita su objeto
con el permiso del lector. El registro local `restore-v1` vincula la versión
firmada con el destino original. HiveScope verifica el objeto en un archivo
temporal privado y compara sus bytes y su longitud con el archivo de destino.
[Registro de la recuperación](file-catalog.md)

- **Confirmado.** `Save confirmed.` indica que los bytes coinciden, se han
  sincronizado el archivo y su directorio padre, y la ruta sigue apuntando a
  ese archivo. El directorio del intento queda disponible para repetir la
  comprobación. Puedes eliminar ese directorio después de confirmar el guardado.
- **Diferente.** Si los bytes difieren, se conservan el archivo existente y el
  registro del intento. Para recuperar una copia aparte, ejecuta `recover` con
  un destino nuevo.
- **Sin confirmar.** Si falta el registro o no corresponde al intento, se ha
  revocado el permiso, falla la transferencia o el archivo cambia durante la
  comparación, el guardado sigue sin confirmar. Si el proveedor se desconecta,
  la CLI indica `save remains unconfirmed`. Conserva el destino y el
  directorio del intento. Cuando el proveedor vuelva a estar accesible,
  ejecuta el mismo comando `verify-save`.

El ensayo en LAN virtual conserva entre procesos un registro real de
recuperación de un archivo de 4.194.305 bytes. Una nueva ejecución de la CLI
debe preservar el archivo con su último byte modificado. Otra debe confirmar
los bytes originales. El ensayo también desconecta al proveedor durante la
transferencia del objeto cifrado. El comando debe dejar el guardado sin
confirmar y conservar tanto el archivo de destino como su registro
`restore-v1`. Si el permiso de lectura sigue vigente al reconectar al
proveedor, el mismo comando debe confirmar los 4.194.305 bytes.

Para probar la revocación, reconecta al proveedor después del corte,
revoca el permiso de lectura y espera el mensaje `Revocation confirmed.`
antes de reintentar. Repite `verify-save` con el mismo paquete, el mismo
destino y el mismo directorio del intento. El comando debe informar de la
denegación, recibir cero bytes de contenido del catálogo y dejar el guardado
sin confirmar. El archivo de destino y `restore-v1` deben conservar su
contenido, su identidad y su fecha de modificación.

Para probar el disco lleno (M1-08), mantén el proveedor accesible y el
permiso vigente. En el equipo de reemplazo, coloca el destino y el directorio
del intento en un volumen desechable. Reserva espacio allí con un archivo
de relleno para que el volumen se llene mientras `verify-save` escribe su
archivo privado de comparación. El comando debe dejar el guardado sin
confirmar, eliminar el temporal incompleto y conservar el contenido, la
identidad y la fecha de modificación del destino y de `restore-v1`. Elimina
el archivo de relleno para liberar espacio y repite el mismo comando con las
rutas originales. Debe confirmar los 4.194.305 bytes. La cuota de
almacenamiento del proveedor se aplica a las subidas. Un corte eléctrico
físico requiere una prueba aparte.
[Ensayo en LAN virtual](../../scripts/test-recovery-processes.sh)

En la prueba de cinco bytes ya terminó el proceso que guardó el archivo. Al
reabrirlo se confirma `Hive\n`. Si una edición local cambia solo el último byte
por `!`, la misma comprobación detecta la diferencia y conserva los cinco bytes
de `Hive!`. [Reinicio tras un fallo de sincronización](../../internal/storageformat/publish_test.go) · [Pruebas de reapertura](../../internal/conformance/reconciliation_test.go)

El descubrimiento y la asignación automáticos corresponden al hito 2. La
redundancia y reparación con tres proveedores, la interfaz de escritorio y el
acceso móvil, el cómputo privado y los servicios persistentes tienen alcance y
criterios propios. [Hoja de ruta](roadmap.md)
