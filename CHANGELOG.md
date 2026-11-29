# Changelog / Registro de cambios

## Unreleased / Sin publicar

- Established the HiveScope community P2P resource-network design and roadmap.
- Added equivalent English and Spanish documentation and contribution policies.
- Added an optional ECC guide and original assistant instructions.
- Adapted the animated banners for the storage project, retaining MIT attribution.
- Added documentation checks; no storage or AI software is released.
- Added the `hivescope recover` desktop command to restore one encrypted snapshot
  from an enrolled LAN provider to a new local file using a hidden passphrase prompt.
- Added `hivescope serve` for Linux providers to reopen a prepared store and
  make its committed snapshot available to an authorized replacement over the LAN.
- Added `hivescope init-provider` to enroll an empty Linux store from the
  owner's public agreement and save the provider's identity in the GNOME keyring.
- Added `init-owner` and `confirm-owner` to create a public enrollment on Linux
  and pin the responding provider after verifying its fingerprint and the terms.
- Added Linux commands `export-authority`, `restore-authority` and `revoke-access`.
  An owner can restore the encrypted authority in a new profile and revoke a
  confirmed agreement's read grant using both parties' signed records.
- Added `grant-read` for the original Linux owner profile. It saves the first
  signed read grant before delivery and resends it if the acknowledgment is lost.
- Added `backup`, `backup --resume` and `export-recovery` on Linux to create a
  first encrypted snapshot, publish it to an enrolled provider and export its
  password-protected recovery package. The provider can enable uploads with
  a physical disk budget using `serve --upload-quota-mib`.

- Se definieron el diseño y la hoja de ruta de la red comunitaria P2P HiveScope.
- Se añadieron documentación y reglas de contribución equivalentes en inglés y español.
- Se incorporaron una guía opcional de ECC e instrucciones originales para asistentes.
- Se adaptaron los banners animados al proyecto de almacenamiento, conservando su atribución MIT.
- Se añadieron comprobaciones documentales; no se publica software de almacenamiento ni IA.
- Se añadió el comando de escritorio `hivescope recover` para recuperar una copia
  cifrada desde un proveedor registrado en la LAN y guardarla en un archivo nuevo.
  La contraseña se introduce en una terminal con el eco desactivado.
- Se añadió `hivescope serve` para que un proveedor Linux pueda reabrir su
  almacén y entregar la copia guardada a un equipo autorizado en la red local.
- Se añadió `hivescope init-provider` para dar de alta un almacén Linux vacío
  con el acuerdo público del propietario y guardar la clave del proveedor en el llavero de GNOME.
- Se añadieron `init-owner` y `confirm-owner` para generar la inscripción pública
  en Linux y registrar al proveedor después de verificar su huella y los términos.
- Se añadieron los comandos Linux `export-authority`, `restore-authority` y
  `revoke-access`. El propietario puede restaurar la autoridad cifrada en un perfil
  nuevo y revocar el permiso de lectura del acuerdo confirmado usando los registros
  firmados que conservan ambas partes.
- Se añadió `grant-read` para el perfil Linux del propietario original. Guarda
  el primer permiso de lectura firmado antes de enviarlo y lo reenvía si se pierde
  la confirmación.
- Se añadieron `backup`, `backup --resume` y `export-recovery` en Linux para
  crear una primera copia cifrada, publicarla en el proveedor registrado y
  exportar su paquete de recuperación protegido con contraseña. El proveedor
  puede habilitar las subidas con una cuota física mediante `serve --upload-quota-mib`.
