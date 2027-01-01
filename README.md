# Andromeda USB

Aplicación de escritorio para preparar una memoria de instalación de [Andromeda Linux](https://github.com/andrefgv97/andromeda-linux) en un PC Intel o AMD. La aplicación usa la edición estándar **x86_64** de la publicación más reciente. La ISO se descarga por separado y queda guardada en tu equipo.

**[Descargar Andromeda USB para Windows x64](https://github.com/andrefgv97/andromeda-usb/releases/latest/download/AndromedaUSB.exe)** · [Paquete ZIP, sumas SHA-256 y notas de la versión](https://github.com/andrefgv97/andromeda-usb/releases/latest)

> [!WARNING]
> Grabar la imagen borra los datos de la memoria seleccionada. Antes de confirmar, comprueba el modelo y la capacidad. La primera versión se ha probado con una unidad simulada. Falta validarla en una USB física desde Windows.

![Interfaz de Andromeda USB con la versión de la ISO, la carpeta de descarga y el selector de memoria](docs/andromeda-usb.png)

## Crear una USB de arranque

1. Guarda `AndromedaUSB.exe` en el disco interno y ábrelo en Windows 10 u 11 de 64 bits. Si falta [Microsoft Edge WebView2](https://developer.microsoft.com/microsoft-edge/webview2/), la app ofrece abrir la página de Microsoft.
2. Revisa la versión y la carpeta que aparecen en pantalla. Pulsa **Descargar ISO**. Deja al menos 7 GB libres para la versión 1.0.2. La carpeta debe admitir archivos de más de 4 GB, por ejemplo en NTFS. Si la ISO oficial ya está en esa carpeta con su nombre original, pulsa **Verificar ISO** para reutilizarla.
3. **Guarda una copia de lo que tengas en la USB. Al grabar perderás su contenido.** Conecta una memoria USB extraíble de 16 GB o más. Cierra las ventanas y archivos que estén abiertos en ella. Elige la memoria por su modelo, letra y capacidad. Usa **Actualizar** si es necesario.
4. Pulsa **Grabar USB**. Acepta la solicitud de administrador de Windows si corresponde. Comprueba que el disco, el modelo, el tamaño y el identificador de la ventana de confirmación coinciden con tu elección. Elige **No** ante cualquier duda.
5. Espera a que la aplicación termine de grabar y de leer la USB completa hasta el último byte de la ISO. Si Windows sugiere formatear la unidad, elige **Cancelar**. Cuando aparezca **Tu USB de arranque está lista**, expúlsala con seguridad.
6. Abre el menú de arranque del PC al encenderlo y elige la entrada UEFI de la USB. En el menú de Andromeda deja **Comprobar la ISO e instalar Andromeda Linux**. Antes de iniciar la instalación guarda tus archivos y revisa el disco de destino en el PC. Ese disco también se puede borrar.

La grabación crea un instalador. Para los pasos de instalación y Secure Boot, consulta la [guía de la distribución](https://github.com/andrefgv97/andromeda-linux#instalar-con-la-iso).

## Si algo falla

- **Descarga interrumpida.** Selecciona la misma carpeta y pulsa **Reanudar descarga**. El archivo parcial se asocia a la suma SHA-256, por lo que no se mezclan versiones. Si hay una ISO con el nombre esperado y contenido distinto, se conserva. Muévela, cámbiale el nombre o elige otra carpeta.
- **GitHub no responde.** Hace falta conexión para consultar las publicaciones y sus manifiestos. La API pública limita las consultas sin sesión. Vuelve a intentarlo más tarde si recibes un límite de solicitudes.
- **Memoria ausente.** Se excluyen los discos internos y las unidades que Windows identifica como fijas, incluso algunos SSD USB. La memoria debe tener un identificador de dispositivo disponible, bus USB, tipo extraíble y sectores lógicos de 512 bytes. La app exige al menos 15.000.000.000 bytes para admitir las capacidades reales de memorias nominales de 16 GB.
- **No se puede bloquear la USB.** Cierra cualquier aplicación que la esté usando y revisa su protección de escritura. La aplicación necesita el módulo Storage de Windows PowerShell para comprobar los discos de sistema y arranque.
- **Falla de escritura o verificación.** No uses esa memoria para instalar. Vuelve a grabarla o utiliza otra. Si usas una herramienta alternativa, la ISO verificada está en la carpeta que elegiste.

## Cómo funciona

- La interfaz y sus imágenes están incluidas en el ejecutable. Se consulta [GitHub Releases](https://api.github.com/repos/andrefgv97/andromeda-linux/releases/latest) por HTTPS y se valida el manifiesto de la misma versión. Los nombres de archivos, la arquitectura, los tamaños y las sumas deben coincidir. El formato esperado es `andromeda-linux-<versión>-x86_64.json` y sus partes numeradas.
- La descarga se escribe en un único archivo provisional. Se verifica cada parte y la ISO final antes de darle el nombre definitivo. La verificación detecta cambios respecto a la publicación. Depende de la confianza en la cuenta y en el repositorio de origen.
- La interfaz se ejecuta con los permisos del usuario. Para grabar se abre un proceso separado mediante UAC. Los procesos comprueban su identidad y se comunican por una canalización local. Se vuelve a identificar el dispositivo y se solicita una confirmación con **No** como opción predeterminada.
- El proceso comprueba la ISO con el archivo abierto y protegido contra modificaciones. Bloquea los volúmenes del destino, graba la imagen en el disco físico y lee los bytes escritos para comparar su SHA-256. Si una USB de mayor capacidad conserva una cabecera GPT de respaldo antigua, se invalida su firma al final del dispositivo. No es un borrado seguro de datos.

## Compilar y probar

En Windows x64 con Go 1.26.12 o posterior, desde la carpeta del proyecto, usa PowerShell.

```powershell
go mod verify
go generate .
go test ./...
go vet ./...
go build -trimpath -buildvcs=false -ldflags="-s -w -H=windowsgui" -o AndromedaUSB.exe .
```

En Linux, ejecuta también `go test -race ./...`. Para la compilación cruzada antepón `GOOS=windows GOARCH=amd64 CGO_ENABLED=0` a la orden `go build`. El paso `go generate .` genera los recursos de Windows con go-winres 0.3.3. La herramienta de comprobación `go run ./internal/release/cmd/check` consulta la publicación. Si se añade una carpeta como argumento, también descarga y comprueba la ISO.

Las pruebas usan archivos temporales y dispositivos simulados. Para probar una ISO completa, define `ANDROMEDA_TEST_ISO` con su ruta y `ANDROMEDA_TEST_SHA256` con la suma esperada antes de ejecutar `go test -v -run TestFullImage ./internal/usb`. La prueba requiere espacio temporal equivalente a una ISO. Para probar la interfaz web embebida con un puente simulado, instala Playwright en Node.js, define `CHROMIUM` con la ruta al navegador y ejecuta `node tests/ui.cjs`.

### Alcance de las pruebas de esta entrega

Se descargó la ISO 1.0.2 x86_64 (6.229.262.336 bytes) y se verificó su SHA-256 `872c4a800722f2c4f8e97472776031abee2663d9a763b67fcc3e6a5178777533`. Se completó la escritura y lectura de control sobre un archivo temporal. Se verificaron la compilación cruzada para Windows x64 y la interfaz en Chromium con datos de prueba. El ejecutable no tiene firma Authenticode. Queda pendiente probar el ejecutable, UAC y la grabación en una memoria física en Windows.

## Créditos

Los logotipos proceden de [Andromeda Linux v1.0.2](https://github.com/andrefgv97/andromeda-linux/tree/v1.0.2/system_files/usr/share), con licencia Apache 2.0. La ilustración de la galaxia se genera con el programa de la carpeta `art`. Las licencias de los componentes se incluyen en `licenses` y en **Ayuda → Créditos y licencias**.
