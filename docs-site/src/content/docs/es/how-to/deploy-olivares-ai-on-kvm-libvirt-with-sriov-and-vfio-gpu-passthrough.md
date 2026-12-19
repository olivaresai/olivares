---
title: "Desplegar Olivares AI en KVM/libvirt con SR-IOV y passthrough de GPU VFIO"
description: >-
  Endurezca hosts bare-metal Linux KVM/QEMU (libvirt) que ejecutan VMs autoalojadas
  de Olivares AI con passthrough de GPU IOMMU/VFIO para inferencia local dedicada,
  aislamiento de red SR-IOV/MACVTAP, confinamiento SELinux sVirt y almacenamiento qcow2/LUKS cifrado.
---

Ejecutar Olivares AI autoalojado en máquinas virtuales KVM/QEMU endurecidas
sobre Linux bare-metal combina aislamiento estricto a nivel de hipervisor con
acceso directo (passthrough) a GPU y red. Al separar el plano de gestión del
hipervisor del plano de control de Olivares AI y de los tiempos de ejecución de
inferencia local, se contiene el radio de impacto en cómputo, dispositivos PCIe,
red y almacenamiento persistente.

Esta guía explica cómo configurar passthrough de GPU mediante IOMMU/VFIO,
aislamiento de red con SR-IOV y MACVTAP, confinamiento SELinux sVirt, volúmenes
cifrados con LUKS y el endurecimiento de Olivares AI dentro del invitado.

:::note[Límite operativo]
Olivares AI se ejecuta dentro de la VM invitada como un despliegue Linux
autoalojado estándar (paquete firmado, binario estático o contenedor) y no
incluye un controlador personalizado de `libvirt` ni un complemento de
hipervisor. Los controles siguientes emplean mecanismos estándar de Linux KVM,
QEMU, `libvirt`, VFIO, SR-IOV, SELinux sVirt y LUKS para aislar el entorno del
invitado.
:::

## 1. Arquitectura de referencia y separación del radio de impacto

Mantenga el hipervisor bare-metal mínimo: ejecute solo KVM, `libvirtd`,
supervisión del host y cifrado de almacenamiento. No ejecute servicios de
usuario ni modelos de inferencia directamente en el hipervisor.

| Capa | Responsabilidad | Control de aislamiento | Beneficio sobre el radio de impacto |
|---|---|---|---|
| **Host bare-metal KVM** | Planificación del hipervisor, IOMMU, gestión de PF SR-IOV, desbloqueo LUKS | VLAN de gestión dedicada fuera de banda, paquetes mínimos, SELinux *enforcing* | Un compromiso en una VM no alcanza los sockets de gestión del host ni otras VMs |
| **VM de plano de control de Olivares AI** | Ejecuta `olivares.service` (`:8443` HTTPS, `:8444` gRPC) y `/var/lib/olivares` | VF SR-IOV o VLAN MACVTAP dedicada, etiqueta MCS sVirt, disco cifrado | Aísla claves de firma de auditoría, material TLS y el registro de gobernanza frente a cargas de inferencia |
| **VM de inferencia local dedicada (opcional)** | Ejecuta modelos LLM/embeddings locales sobre una GPU dedicada | Grupo IOMMU exclusivo con `vfio-pci`, VLAN separada, sin acceso a claves de Olivares AI | Fallos en el controlador GPU o runtime de modelos quedan contenidos en el invitado de inferencia |
| **Almacenamiento de respaldo** | Discos persistentes de VM y `/var/lib/olivares` | LUKS2/dm-crypt en host o volúmenes `libvirt` cifrados + LUKS en invitado | Protege datos en reposo frente a robo físico o retirada de discos |

Consulte los límites de confianza globales en el
[modelo de seguridad](/es/explanation/security/security-model/) y el
[modelo de amenazas](/es/explanation/security/threat-model/).

## 2. Habilitar IOMMU y vincular GPUs a `vfio-pci`

### Paso 1: Activar IOMMU en el kernel del host

Edite `/etc/default/grub` y añada a `GRUB_CMDLINE_LINUX`:

- **CPU Intel:** `intel_iommu=on iommu=pt`
- **CPU AMD:** `amd_iommu=on iommu=pt`

Regenere GRUB y reinicie:

```bash
# RHEL / AlmaLinux / Rocky Linux
sudo grub2-mkconfig -o /boot/grub2/grub.cfg
# Ubuntu / Debian
sudo update-grub
sudo systemctl reboot
```

### Paso 2: Verificar el aislamiento de grupos IOMMU

```bash
for g in $(find /sys/kernel/iommu_groups/* -maxdepth 0 -type d | sort -V); do
  echo "IOMMU Group ${g##*/}:"
  for d in "$g"/devices/*; do
    echo -e "\t$(lspci -nns "${d##*/}")"
  done
done
```

### Paso 3: Vincular la GPU a `vfio-pci`

```bash
cat <<'EOF' | sudo tee /etc/modprobe.d/vfio.conf
options vfio-pci ids=10de:26b1,10de:22ba
softdep nouveau pre: vfio-pci
softdep nvidia pre: vfio-pci
softdep amdgpu pre: vfio-pci
EOF

sudo dracut --force
# En Ubuntu/Debian: sudo update-initramfs -u
```

Tras reiniciar, verifique con `lspci -nnk -d 10de:26b1` que el controlador activo
es `vfio-pci`, y adjunte el dispositivo PCI en el XML de `libvirt`:

```xml
<hostdev mode='subsystem' type='pci' managed='yes'>
  <source>
    <address domain='0x0000' bus='0x41' slot='0x00' function='0x0'/>
  </source>
</hostdev>
```

## 3. Aislar la red del invitado con SR-IOV y MACVTAP

Nunca conecte invitados de Olivares AI al mismo puente Linux usado para SSH o
IPMI del hipervisor.

### Opción A: Funciones virtuales SR-IOV (recomendado en bare-metal)

```bash
echo 4 | sudo tee /sys/class/net/ens1f0/device/sriov_numvfs
sudo ip link set ens1f0 vf 0 vlan 210 spoofchk on trust off
```

Adjunte la VF en el XML de `libvirt`:

```xml
<interface type='hostdev' managed='yes'>
  <source>
    <address type='pci' domain='0x0000' bus='0x18' slot='0x10' function='0x0'/>
  </source>
  <vlan>
    <tag id='210'/>
  </vlan>
</interface>
```

### Opción B: MACVTAP en modo `private`

Si la NIC no admite SR-IOV, use MACVTAP en modo `private` sobre una subinterfaz
VLAN dedicada (`ens1f0.210`):

```xml
<interface type='direct'>
  <source dev='ens1f0.210' mode='private'/>
  <model type='virtio'/>
</interface>
```

Aplique reglas de cortafuegos para `:8443` (HTTPS) y `:8444` (gRPC) siguiendo
[Instalar en su red](/es/how-to/install-on-your-network/).

## 4. Aplicar confinamiento SELinux sVirt

Verifique en `/etc/libvirt/qemu.conf`:

```ini
security_driver = "selinux"
security_default_confined = 1
security_require_confined = 1
dynamic_ownership = 1
```

Asegure etiquetado dinámico en el XML del dominio:

```xml
<seclabel type='dynamic' model='selinux' relabel='yes'/>
```

Compruebe las etiquetas MCS activas con `ps -eZ | grep qemu-kvm`: cada VM debe
ejecutarse bajo `svirt_t` con un par `cX,cY` único.

## 5. Cifrar el almacenamiento del invitado con LUKS y `qcow2`

El directorio `/var/lib/olivares` almacena la base de datos, la clave de firma
de auditoría Ed25519 y el material TLS.

1. **Volumen LUKS2 en el host o imagen `qcow2` cifrada:**

   ```bash
   qemu-img create -f qcow2 \
     --object secret,id=sec0,file=/etc/libvirt/secrets/olivares-disk.key,format=raw \
     -o encrypt.format=luks,encrypt.key-secret=sec0 \
     /var/lib/libvirt/images/olivares-ai.qcow2 100G
   ```

2. **LUKS dentro del invitado para `/var/lib/olivares`:** Cifre el dispositivo
   de bloques dentro de la VM para separar administradores del hipervisor y
   operadores de Olivares AI.
3. **Copias externas de recuperación:** Programe exportaciones `olivares dr
   backup` fuera del host; consulte
   [Copia de seguridad y restauración](/es/how-to/backup-and-restore/).

## 6. Desplegar y endurecer Olivares AI dentro de la VM

1. Instale Olivares AI desde el repositorio firmado siguiendo
   [Instalar desde un paquete](/es/how-to/install-from-packages/) o
   [Autoalojar Olivares AI](/es/how-to/self-hosting/).
2. Mantenga TLS habilitado por defecto, consuma el token de configuración de un
   solo uso y coloque su ingress TLS confiable delante de `:8443`.
3. Exija TLS mutuo para colectores remotos con `--grpc-client-ca` (Olivares AI Business) en `:8444`.
4. Aplique la guía completa en
   [Endurecer un despliegue](/es/how-to/security-hardening/).

## 7. Lista de verificación

- [ ] `dmesg | grep -iE 'DMAR|IOMMU'` confirma IOMMU activo en el host bare-metal.
- [ ] `lspci -nnk` confirma que la GPU está vinculada a `vfio-pci` en un grupo IOMMU aislado.
- [ ] `ip link show ens1f0` confirma VLAN, `spoofchk on` y `trust off` en la VF de Olivares AI.
- [ ] `ps -eZ | grep qemu` muestra `svirt_t` con categorías MCS únicas y `getenforce` devuelve `Enforcing`.
- [ ] `cryptsetup status` / `qemu-img info` confirma el cifrado activo del volumen.
- [ ] `systemctl is-active olivares` devuelve `active` dentro de la VM y esta no alcanza la VLAN de gestión del hipervisor.

## 8. Resolución de problemas

| Síntoma | Causa probable | Solución |
|---|---|---|
| La VM falla al iniciar con `group N is not viable` | Otro dispositivo PCI comparte el grupo IOMMU de la GPU y usa un controlador del host | Mueva la GPU a una ranura PCIe directa a la CPU con ACS; evite parches `pcie_acs_override` en producción |
| El passthrough de GPU se bloquea en el segundo arranque | La GPU carece de un reinicio limpio PCIe FLR | Use herramientas de reinicio del fabricante o reinicie el host antes de reasignar la GPU |
| Sin conectividad de red en la VF SR-IOV | El puerto trunk del switch no permite la VLAN o `spoofchk` descartó una MAC distinta | Verifique la etiqueta VLAN en el switch y haga coincidir la MAC del invitado con el XML de `libvirt` |
| `libvirt` deniega acceso al disco con AVC de SELinux | La imagen está fuera de `/var/lib/libvirt/images` o carece de contexto `virt_image_t` | Mueva la imagen al almacén estándar o aplique `semanage fcontext` y `restorecon -Rv` |
| La VM cifrada no arranca de forma desatendida | Frase de paso LUKS o `virsh secret` no disponible al arranque | Verifique `virsh secret-list` y permisos `0600` (`root:root`), o configure Tang/Clevis |

## Guías relacionadas

- [Endurecer un despliegue](/es/how-to/security-hardening/)
- [Autoalojar Olivares AI](/es/how-to/self-hosting/)
- [Instalar desde un paquete](/es/how-to/install-from-packages/)
- [Copia de seguridad y restauración](/es/how-to/backup-and-restore/)
- [Modelo de amenazas](/es/explanation/security/threat-model/)
