<!-- docs-pair: physical-lan-trial; revision: 2 -->

[English](../en/physical-lan-trial.md) | [Español](physical-lan-trial.md) | [Índice](README.md)

# Probar la recuperación y la revocación en una LAN física

¿Puede el equipo de reemplazo recuperar los bytes correctos con el original
apagado? ¿Puede un lector que ya sabe dónde está el archivo volver a obtenerlo
tras revocar su permiso? Usa la misma copia, el mismo lector y el mismo almacén
desde la subida hasta comprobar las dos lecturas denegadas.

## Antes de apagar el equipo original

Usa tres computadoras distintas en la misma LAN para el propietario original,
el proveedor Linux y el reemplazo. Los comandos de esta guía usan Linux.
Compila la misma revisión en las tres. Elige directorios de trabajo privados,
perfiles nuevos y un permiso que siga vigente durante el ensayo. Registra
la revisión con `git rev-parse HEAD`. El proveedor debe seguir accesible en la
dirección IPv4 y el puerto TCP de la LAN que figuran en el paquete.

1. En el original y el proveedor, sigue el [procedimiento de alta y confirmación en Linux](readiness.md#dar-de-alta-al-propietario-en-linux).
   Inicia `serve` con una cuota de subida positiva, confirma la huella del
   proveedor y ejecuta `grant-read`.
2. En un directorio privado nuevo del original, crea un archivo sintético con
   `head -c 4194305 /dev/urandom > source.bin`. Entrega al observador una
   copia exacta llamada `reference.bin` en un medio independiente sin conexión.
   Mantén esa referencia fuera de la cuenta de reemplazo durante todo el ensayo.
3. [Guarda el archivo y exporta su paquete de recuperación cifrado](readiness.md#guardar-un-archivo-y-exportar-su-paquete-de-recuperación).
   Elige `source.bin` como origen. Espera el mensaje `Snapshot stored.` y
   transfiere `snapshot.hsrp` al reemplazo. Entrega la contraseña por separado.
4. [Exporta y restaura la autoridad](readiness.md#recuperar-la-administración)
   en otra cuenta Linux que siga disponible al apagar el original. Entrega a
   esta cuenta de administración el `confirmed.json` de confianza y el último
   `first-read.grant` del propietario con el nombre `owner.grant`. Mantén
   la autoridad, el archivo fuente y los archivos del proveedor fuera de la
   cuenta de reemplazo.
5. Detén `serve` y espera a que termine. En el equipo proveedor,
   [exporta el registro firmado](readiness.md#exportar-el-registro-firmado-del-proveedor-en-linux)
   a un directorio privado nuevo fuera del almacén. Entrega el archivo a
   la cuenta de administración. Para este permiso recién emitido, el mensaje
   esperado es `Provider grant exported.`.

   ```sh
   mkdir -m 700 "$HOME/trial-evidence"
   ./hivescope export-grant --profile "$HOME/hivescope-provider" \
     --output "$HOME/trial-evidence/provider.grant"
   ```

   Si el mensaje es `Pending revocation exported.`, la revocación anterior
   sigue pendiente de confirmación. Reinicia al proveedor y usa el registro
   exportado para [reintentar esa revocación](readiness.md#enviar-o-reintentar-la-revocación).
   Utiliza un acuerdo nuevo con un permiso vigente para el ensayo de recuperación.

6. Vuelve a iniciar `serve` con el mismo perfil. Apaga la computadora original
   y mantenla apagada. Verifica que el reemplazo tenga únicamente el paquete
   de lectura y su contraseña para este acuerdo.

## Recuperar, revocar y medir

En el equipo de reemplazo, elige un destino nuevo dentro de un directorio
privado vacío en un sistema de archivos local. Ejecuta el comando en una
terminal interactiva.

```sh
mkdir -m 700 restored
./hivescope trial-recovery --package snapshot.hsrp --destination restored/result.bin
```

1. Introduce la contraseña del paquete cuando la terminal la solicite con el
   eco desactivado. Al aparecer el mensaje de guardado, deja el proceso
   abierto. Conserva el localizador verificado para pedir el objeto
   directamente más adelante.
2. Lleva una copia de `restored/result.bin` al observador como `before.bin`.
   Allí ejecuta la comparación con la misma versión de HiveScope. Continúa
   solo si el código de salida es 0, que confirma que coinciden todos los
   bytes y la longitud.

   ```sh
   ./hivescope trial-compare --reference reference.bin --recovered before.bin
   ```

3. Desde la cuenta de administración restaurada, revoca el permiso con los dos
   registros obtenidos por separado. Sustituye la dirección de ejemplo por la
   del proveedor que diste de alta.

   ```sh
   ./hivescope revoke-access --profile "$HOME/hivescope-admin" --provider 192.168.1.20:4001 \
     --owner-grant owner.grant --provider-grant provider.grant
   ```

4. Espera el mensaje `Revocation confirmed.`. Detén el proceso del proveedor
   e inicia otro desde la misma cuenta Linux con el mismo almacén, la misma
   identidad y el llavero de inicio desbloqueado. Usa el mismo punto de conexión
   y espera el mensaje `Provider ready.`.

   ```sh
   ./hivescope serve --profile "$HOME/hivescope-provider" --listen 192.168.1.20:4001
   ```

5. En la terminal del reemplazo que sigue abierta, escribe `revoked` y pulsa
   Intro. El lector anterior debe recibir `DENIED` en cada solicitud firmada
   con un reto nuevo. Una solicita el catálogo y la otra el objeto cuyo
   localizador ya conoce. Comprueba que el proceso termine correctamente y
   muestre los dos resultados siguientes.

   ```text
   Catalog: DENIED, 0 content bytes
   Object: DENIED, 0 content bytes
   ```

   El cero cuenta los bytes de contenido del elemento. Cada conexión transmite
   una trama de error y debe terminar inmediatamente después. Un tiempo de
   espera agotado, un proveedor inaccesible o la denegación de solo el catálogo
   dejan el resultado sin verificar.
6. Vuelve a llevar el archivo actual `restored/result.bin` al observador, esta
   vez como `after.bin`. Ejecuta allí la comparación y verifica el código de
   salida 0 para confirmar que la copia sigue intacta.

   ```sh
   ./hivescope trial-compare --reference reference.bin --recovered after.bin
   ```

Registra la revisión, los sistemas operativos, el tipo de LAN (física o virtual),
la longitud del archivo, las dos comparaciones, el apagado observado, la
confirmación y el reinicio del proveedor, y los dos recuentos de bytes de
contenido. Excluye del informe paquetes, contraseñas, claves, direcciones de
red y registros personales.

## Ensayar en una LAN virtual

El [ensayo en Linux](readiness.md#recuperar-después-de-cerrar-el-proceso-del-propietario)
usa cuentas aisladas y espacios de red sobre un solo núcleo. Desde la raíz del
repositorio, con los requisitos indicados, ejecuta `bash scripts/test-recovery-processes.sh`.
La aceptación en hardware requiere ejecutar el procedimiento anterior en equipos distintos.
