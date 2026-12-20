# portmon

Registra los cambios de puertos. Por defecto comprueba si las IP remotas aceptan conexiones TCP. En Linux también puede leer los sockets TCP y UDP y medir cambios desde el arranque, en la máquina local o por SSH.

### Uso

```bash
./portmon ~/ips-lab
./portmon ~/ips-lab -o
./portmon acceso.log -l
./portmon acceso.log -c 22,80,443 -o
./portmon local -e 1s
./portmon 192.168.1.10 -u admin -w -o
./portmon ~/ips-lab -u admin -i ~/.ssh/id_ed25519 -p 2222
./portmon ips.txt -u admin -t 60
```

Usá `./portmon -h` para mostrar la ayuda en inglés. La terminal usa color salvo que definas `NO_COLOR=1`.

| Comando | Qué hace | Qué guarda |
|---|---|---|
| `./portmon ~/ips-lab` | Consulta ahora y cada 30 minutos hasta Ctrl+C. | Actualiza el JSON y agrega eventos nuevos al log. |
| `./portmon ~/ips-lab -o` | Consulta una sola vez y termina. | Guarda el mismo JSON y los mismos eventos que el modo continuo. |
| `./portmon ~/ips-lab -l` | Solo muestra los destinos, sin conectarse. | No escribe archivos. |

En ambos modos de monitoreo, la siguiente ejecución retoma el estado de `ips-lab_scan.json`. Si nada cambió, la terminal muestra el resumen TCP y `ips-lab_scan.log` queda igual. Con `-o` el programa devuelve un código de error si falla algún equipo. Usá `-t` para indicar minutos o `-e` para intervalos como `1s` o `500ms`.

### Archivos de texto

Podés pasarle una lista, un log, un CSV o un JSON directamente. Extrae las IPv4 e IPv6 en orden de aparición, aunque haya varias por línea. Omite duplicados, texto sin IP y comentarios desde `#`. Una línea con `local` o `localhost` incluye la máquina local. Con `-l` imprime los destinos y termina sin conectar ni escribir archivos.

```text
origen=192.0.2.10:54321 destino=[2001:db8::25]:443
servidor,192.0.2.10,activo
interfaz 192.0.2.15/24  # equipo de pruebas
```

En este ejemplo encuentra `192.0.2.10`, `2001:db8::25` y `192.0.2.15`. El prefijo `/24` aporta una sola dirección. Los puertos escritos en el archivo se ignoran.

### Comprobación TCP

Para cada IP remota se comprueban los puertos **22, 25, 53, 80, 443, 445, 3389, 8006, 8080 y 8443**. Con `-c 80,443` elegís tu propia lista. La comprobación abre y cierra la conexión sin enviar datos de aplicación ni iniciar sesión, incluso en el puerto 22. Espera hasta un segundo por puerto.

La primera ronda muestra los puertos abiertos por IP. Una conexión rechazada confirma que el puerto está cerrado. Si vence la espera, el puerto queda sin confirmar y se conserva el último estado conocido. Si ningún puerto da una respuesta concluyente, se registra un error del equipo. El modo TCP usa la hora UTC del monitor y solo informa lo que se puede comprobar desde su red.

El destino `local` y las IP de la propia máquina usan el inventario de Linux. Con `-c` también podés comprobar una IP propia por TCP. Al pasar de inventario a TCP o viceversa, la primera lectura válida inicia una nueva comparación en el mismo historial.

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

SSH se activa para las IP remotas únicamente al especificar `-u`, `-p`, `-i`, `-w` o `-k`. Para usar los valores habituales basta con `-p 22`. Estas opciones son incompatibles con `-c`.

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

El monitor escribe en el directorio actual o en `-d RUTA`. Para `ips.txt` usa `ips_scan.log` y `ips_scan.json`. Para `192.0.2.10` usa `192.0.2.10_scan.log` y `192.0.2.10_scan.json`. En los nombres IPv6 sustituye los dos puntos por guiones bajos. El JSON conserva el último estado válido por equipo para reanudar la comparación. El log agrega únicamente eventos.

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
