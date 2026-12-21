# portmon

Registra los cambios de puertos. En las IP privadas del laboratorio comprueba los **65 535 puertos TCP y UDP** sin iniciar sesión. En otras IP remotas usa TCP. En Linux también puede leer los sockets TCP y UDP y medir cambios desde el arranque, en la máquina local o por SSH.

### Uso

```bash
./portmon ~/ips-lab
./portmon ~/ips-lab -o
./portmon acceso.log -l
./portmon ~/ips-lab -p 22,53,443 -o
./portmon acceso.log -p 443 -o
./portmon local -e 1s
./portmon 192.168.1.10 -u admin -w -o
./portmon ~/ips-lab -u admin -i ~/.ssh/id_ed25519 -p 2222
./portmon ips.txt -u admin -t 60
```

Usá `./portmon -h` para mostrar la ayuda en inglés. En la terminal las IP se resaltan en cian y los puertos abiertos en verde. Podés desactivar el color con `NO_COLOR=1`. La salida redirigida, el log y el JSON quedan sin códigos de color.

| Comando | Qué hace | Qué guarda |
|---|---|---|
| `./portmon ~/ips-lab` | Consulta ahora y cada 30 minutos hasta Ctrl+C. | Actualiza el JSON y agrega eventos nuevos al log. |
| `./portmon ~/ips-lab -o` | Consulta una sola vez y termina. | Guarda el mismo JSON y los mismos eventos que el modo continuo. |
| `./portmon ~/ips-lab -l` | Solo muestra los destinos, sin conectarse. | No escribe archivos. |

En ambos modos de monitoreo, la siguiente ejecución retoma el estado de `ips-lab_scan.json`. Si nada cambió, la terminal muestra el resumen y `ips-lab_scan.log` queda igual. Con `-o` el programa devuelve un código de error si falla algún equipo. Usá `-t` para indicar minutos o `-e` para intervalos como `1s` o `500ms`.

### Archivos de texto

Podés pasarle una lista, un log, un CSV o un JSON directamente. Extrae las IPv4 e IPv6 en orden de aparición, aunque haya varias por línea. Omite duplicados, texto sin IP y comentarios desde `#`. Una línea con `local` o `localhost` incluye la máquina local. Con `-l` imprime los destinos y termina sin conectar ni escribir archivos.

```text
origen=192.0.2.10:54321 destino=[2001:db8::25]:443
servidor,192.0.2.10,activo
interfaz 192.0.2.15/24  # equipo de pruebas
```

En este ejemplo encuentra `192.0.2.10`, `2001:db8::25` y `192.0.2.15`. El prefijo `/24` aporta una sola dirección. Los puertos escritos en el archivo se ignoran.

### Comprobación de red sin SSH

Sin `-p` se comprueban los puertos del 1 al 65535. Con `-p 22,53,443` se comprueban solo esos tres números en ambos protocolos. Se eliminan los duplicados y el resumen se ordena por número. Se conserva `-c` como alias de `-p` fuera del modo SSH.

Una ronda completa tarda unos **27 minutos** por grupo de hasta cinco equipos. Los dos protocolos se comprueban en la misma ronda. Portmon guarda los cambios confirmados a medida que los detecta, incluso en segundo plano. La terminal muestra los puertos abiertos durante la ronda completa y el resumen al terminar cada IP.

- **TCP** abre y cierra la conexión sin enviar datos de aplicación.
- **UDP** envía un datagrama vacío a cada puerto de las IP privadas (IPv4 privada e IPv6 ULA) y de loopback. Espera hasta un segundo y solo muestra el puerto si recibe una respuesta de esa IP y ese puerto. Un servicio que exige un mensaje específico puede estar activo y no aparecer.

```text
10.0.0.1 · TCP abiertos · 22,443 · UDP abiertos · 53
```

El JSON guarda `tcp` y `udp` por separado y admite historiales anteriores que solo tenían `tcp`. Un rechazo explícito permite registrar el cierre de un puerto que antes estaba abierto. Si vence la espera, el puerto queda en `unconfirmed` y se conserva el último estado conocido para la próxima comparación. Si ningún protocolo da una respuesta concluyente se muestra un error del equipo.

El destino `local` y las IP de la propia máquina usan el inventario de Linux. Con `-p` también podés comprobar una IP propia por red. Al pasar de inventario a comprobación de red o viceversa, la primera lectura válida inicia una nueva comparación en el mismo historial.

### Ver el avance mientras corre

Durante las comprobaciones de red, la terminal muestra un resumen cada 30 segundos aunque no aparezcan puertos abiertos. Podés usar estas teclas sin pulsar Enter.

| Tecla | Qué muestra |
|---|---|
| `Espacio` | El resumen en ese momento. |
| `d` | El avance por IP, el tiempo transcurrido y una estimación de lo que falta. |
| `v` | Activa el detalle automático cada 10 segundos. Volvé a pulsar `v` para regresar al resumen cada 30 segundos. |

```text
23:42:30 UTC · Escaneando · 2/2 equipos activos · 180000/262140 (68.7%)
  10.0.0.1 · 90000/131070 (68.7%) · lleva 18m45s · restante ~8m33s
  10.0.0.2 · 90000/131070 (68.7%) · lleva 18m45s · restante ~8m33s
```

El porcentaje corresponde a los equipos activos. TCP y UDP cuentan por separado, incluso cuando vence la espera. Si una IP lleva cinco segundos sin avanzar, el estado indica cuánto tiempo pasó desde la última actualización. Entre rondas aparece `En espera`.

El estado se muestra en la terminal por `stderr`. Los atajos requieren una entrada interactiva. La opción `-d` sigue indicando el directorio de salida.

## Cómo medir un reinicio

Para observar los primeros segundos instalá el binario **en cada equipo Linux**. Elegí `portmon` en `goinst` (opción 31). El instalador copia el ejecutable a `/opt/4rji/bin/portmon`. La activación del servicio es opcional.

```bash
/opt/4rji/bin/portmon -s | sudo tee /etc/systemd/system/portmon.service >/dev/null
sudo systemctl daemon-reload
sudo systemctl enable --now portmon.service
sudo tail -f /var/lib/portmon/local_scan.log
```

La unidad toma una muestra por segundo desde que dispone del sistema de archivos local. Mantiene el estado en `/var/lib/portmon` y solicita una última lectura al recibir SIGTERM durante un apagado ordenado. Para detenerla y desactivar el arranque automático usá `sudo systemctl disable --now portmon.service`.

Si solo consultás por SSH, el primer inventario tras reiniciar llegará cuando el equipo acepte la conexión. Los cambios anteriores a esa lectura solo se pueden acotar. El historial del servicio local queda en el equipo y es independiente del registro del cliente SSH.

## Inventario por SSH

SSH se activa para las IP remotas únicamente al especificar `-u`, `-i`, `-w` o `-k`. En ese modo, `-p` indica un único puerto del servidor SSH y se rechaza `-c`. Por ejemplo, `-p 2222` por sí solo comprueba ese puerto por red y `-u admin -p 2222` solicita el inventario por SSH.

El cliente usa `$USER` o `-u`, puerto 22 o `-p`, y verifica la identidad del servidor con `~/.ssh/known_hosts` o `-k`. Primero verificá la clave de cada IP por un canal de confianza. Para un puerto distinto de 22 la entrada usa el formato `[IP]:puerto`. Los errores `knownhosts: key mismatch` y `knownhosts: key is unknown` corresponden a la identidad del servidor y requieren revisarla incluso con `-w`.

### Contraseña de la cuenta

```bash
./portmon 192.168.1.10 -u admin -w -o
./portmon ~/ips-lab -u admin -w
```

Usá `-w` sin ningún valor. Portmon pide la contraseña en una terminal interactiva una vez por cada IP remota antes de empezar. La entrada queda oculta. Cada contraseña se mantiene en memoria para reconectar al mismo equipo durante la ejecución. El log y el JSON no guardan contraseñas. Si el inicio de sesión falla después de enviar la contraseña, el monitor detiene los intentos para ese equipo. Volvé a ejecutar el comando para introducirla de nuevo.

### Clave privada y ssh-agent

```bash
./portmon 192.168.1.10 -u admin -i ~/.ssh/id_ed25519
./portmon 192.168.1.10 -u admin -p 2222 -i ~/.ssh/id_rsa -k ~/.ssh/known_hosts
```

Con `-i` elegís una clave privada sin cifrar. Las opciones `-i` y `-w` son incompatibles. Para usar una clave cifrada, cargala en el agente y omití ambas opciones.

```bash
ssh-add ~/.ssh/id_ed25519
./portmon ~/ips-lab -u admin
```

Por defecto el cliente SSH usa `ssh-agent` si está disponible y en su ausencia busca `~/.ssh/id_ed25519`. El cliente integrado no lee `~/.ssh/config`.

La cuenta remota necesita permiso para leer las tablas de `/proc/net`, `/proc/uptime` y `/proc/sys/kernel/random/boot_id`, y un shell compatible con sh que disponga de `cat`, `od` y `awk`. La consulta remota funciona sin instalar portmon en ese equipo.

## Interpretar el historial

El monitor escribe en el directorio donde lo ejecutás o en `-d RUTA`. El encabezado muestra las rutas completas. Para `ips.txt` usa `ips_scan.log` y `ips_scan.json`. Para `192.0.2.10` usa `192.0.2.10_scan.log` y `192.0.2.10_scan.json`. En los nombres IPv6 sustituye los dos puntos por guiones bajos.

En el modo de red el log registra el inicio del primer inventario de cada IP y los cambios confirmados. Si no hay cambios, el log puede quedar igual. El JSON se actualiza al iniciar y terminar cada IP, al registrar eventos y aproximadamente cada minuto mientras siguen las comprobaciones.

Mientras una ronda esté incompleta, el JSON incluye `partial` con la hora de inicio, la última actualización y los contadores `checks_done` y `checks_total`. TCP y UDP cuentan por separado. El campo `last_ok_utc` corresponde a la última ronda completa y válida. Si interrumpís la lectura con Ctrl+C, quedan guardados los cambios confirmados. La ejecución siguiente empieza una ronda nueva y conserva como referencia los puertos pendientes de comprobar.

Para seguir los eventos de una ejecución iniciada en tu carpeta personal con `portmon ~/ips-lab`, usá otra terminal.

```bash
tail -f ~/ips-lab_scan.log
```

Ejemplo de cambios detectados por el inventario de Linux

```text
[2026-12-20T20:00:04.010Z] local TCP 0.0.0.0:443 OPENED uptime=4.01s window=[3.00,4.01]s
[2026-12-20T20:00:12.010Z] local TCP 0.0.0.0:443 CLOSED uptime=12.01s window=[11.00,12.01]s open_for=[6.99,9.01]s
```

La fecha UTC con `Z` indica cuándo el monitor recibió la muestra. En el ejemplo, el puerto 443 comenzó a escuchar entre los 3,00 y los 4,01 segundos del arranque. Dejó de escuchar entre los 11,00 y los 12,01 segundos. La duración estimada va de 6,99 a 9,01 segundos, suponiendo que permaneció abierto entre las observaciones.

| Evento | Significado |
|---|---|
| `BASELINE`, `INITIAL` | Primera lectura y sockets ya presentes. |
| `OPENED`, `CLOSED` | Aparece o desaparece una combinación de protocolo, dirección y puerto. |
| `REBOOT` | Cambió el identificador del arranque. El tiempo activo vuelve a medirse desde cero. |
| `REOPENED`, `ABSENT` | Un puerto del inventario anterior ya está presente o sigue ausente en la primera muestra del nuevo arranque. |
| `ERROR`, `RECOVERED` | Falló una lectura o se recuperó el acceso. Una consulta fallida conserva el inventario anterior. |

El inventario de Linux incluye todos los puertos TCP en escucha y UDP vinculados sin un par fijo, tanto IPv4 como IPv6, en el espacio de red visible para el proceso. La accesibilidad desde otra red depende también del enrutamiento y del cortafuegos. Un cambio que se revierte entre muestras puede pasar inadvertido.

## Compilación

Desde este directorio, con Go 1.26 o posterior, se genera un ejecutable sin dependencias de bibliotecas dinámicas en Linux.

```bash
go test ./...
CGO_ENABLED=0 go build -trimpath -ldflags='-s -w' -o portmon .
./portmon local -o
```
