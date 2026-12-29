---
title: Documents
description: Conversion locale en Markdown avec MarkItDown ; originaux conservés, OCR local en option.
---

**Édition :** toutes les éditions, à partir d’Olivares AI Community.

Conversion locale en Markdown avec MarkItDown ; originaux conservés, OCR local en option.

Les documents PDF, DOCX, PPTX, XLSX, HTML, CSV, JSON, XML, EPUB et ZIP sont convertis localement par Microsoft MarkItDown. Joignez un fichier dans le compositeur de session, téléversez-le dans Mes fichiers ou mentionnez un document du dossier de session avec `@chemin` (`@"chemin avec espaces.pdf"` s’il contient des espaces). L’agent reçoit du Markdown présenté comme contenu documentaire non fiable. Les images jointes conservent leur remise native sous forme d’image tant que l’OCR est désactivé.

La conversion préserve l’original. Un fichier Markdown compagnon est créé à ses côtés ; les téléversements et mentions en session emploient un nom unique afin de laisser intacts les fichiers existants. Le module Documents est activé sur les nouvelles installations et peut être désactivé dans Paramètres > Modules. Si le module est désactivé ou si le convertisseur est absent, les téléversements explicites et les conversions CLI sont refusés. Les pièces jointes déjà converties restent disponibles.

Seules les mentions de documents binaires (PDF, DOCX, PPTX, XLSX, EPUB et ZIP) sont développées automatiquement. Les formats texte comme JSON restent du texte brut. Si une mention ne peut pas être ouverte, convertie ou dotée d’un compagnon Markdown en toute sécurité, le message est envoyé tel quel sans développement. Les mentions ne sont jamais développées récursivement à l’intérieur du contenu converti.

Sur l’hôte du moteur, `olivares files convert report.pdf` crée `report.pdf.md` et affiche son chemin. `--json` affiche `{"path":"..."}`. Un fichier compagnon existant n’est jamais remplacé. Les codes de sortie sont 0 en cas de succès, 1 en cas d’échec de conversion et 2 en cas d’arguments invalides.

Le convertisseur embarqué n’a accès ni au réseau, ni aux extensions, ni aux identifiants de fournisseurs. Le moteur ne lui transmet que les octets bornés du document sur stdin, jamais un dossier utilisateur. Linux Landlock ABI 3 ou version ultérieure ainsi que le filtre d’appels système hors ligne sont requis. Lorsque SELinux est en mode enforcing, ainsi que sous Debian et Ubuntu avec AppArmor, le convertisseur s’exécute en plus dans un domaine ou sous un profil qui lui est propre (`olivares_documents_t`, `olivares-documents`) ; `olivares doctor` l’indique sous `document-converter-confinement`, et vos propres règles AppArmor se placent dans `/etc/apparmor.d/local/olivares-documents`. La conversion est plafonnée à 64 MiB en entrée comme en sortie. Le processus convertisseur dispose d’un délai maximal de 30 secondes en temps réel, de 25 secondes de CPU et d’une limite d’espace d’adressage de 768 MiB. Lorsque l’OCR est configuré, chaque page envoyée au point de terminaison OCR dispose de 60 secondes (dont 5 pour la connexion), et la conversion complète, OCR compris, s’arrête à 120 secondes. Le compositeur accepte un document jusqu’à 64 MiB ; les images conservent la limite de 3,75 MiB des outils. Toute dépendance de format manquante, tout échec de confinement ou tout résultat vide sur un format non numérisé produit une erreur.

Les images ISO Server et conteneur embarquent la fermeture de dépendances Python verrouillée par empreinte depuis `modules/documents/requirements.txt` ; aucun paquet Python n’est installé pendant la conversion. MarkItDown est sous licence MIT ; les licences des dépendances accompagnent leurs métadonnées de distribution installées.

## Scanned pages and OCR

L’OCR est facultatif et désactivé par défaut. Activez Scanned documents (OCR) dans Paramètres > Modules après qu’un administrateur a défini `document_ocr` dans le fichier JSON `OLIVARES_SOURCES_CONFIG` existant du moteur. Désactiver l’OCR rétablit la conversion MarkItDown seule et empêche toute requête OCR. Le module Documents demeure l’unique chemin de conversion et peut être désactivé dans Paramètres > Modules. Par exemple, fusionnez ce champ dans ce fichier en indiquant le digest du modèle déjà provisionné :

```json
{
  "document_ocr": {
    "endpoint": "http://127.0.0.1:10000/v1",
    "model": "Unlimited-OCR-2@sha256:<64 lowercase hex digits>"
  }
}
```

Provisionnez Unlimited-OCR 2 via la procédure de provisionnement de modèles du déploiement avant d’activer ce réglage. Vérifiez et épinglez les poids par SHA-256, puis servez cet instantané immuable via SGLang avec le `--served-model-name` qualifié par digest correspondant. La conversion n’installe jamais de paquets et ne télécharge jamais de poids, y compris au démarrage d’une session. Le point de terminaison est contrôlé par l’administrateur ; l’alias servi déclare l’instantané épinglé de ce déploiement et ne constitue pas une attestation distante des poids. Le code et les poids du modèle sont sous licence MIT. Suivez les [instructions de service amont](https://github.com/baidu/Unlimited-OCR) pour la roue SGLang et la configuration GPU requises. L’inférence sur CPU est réservée aux essais d’une seule page.

Seules les pages dépourvues de texte sont envoyées à l’OCR. L’assistant hors ligne détecte les couches texte des PDF et rend les pages concernées à l’aide des dépendances PDF déjà embarquées. Les images sont décodées et redimensionnées dans ce même assistant confiné. Lorsque l’OCR est actif, les compagnons Markdown des PDF conservent la numérotation et les pages texte. Sans point de terminaison, les PDF utilisent la sortie et les limites MarkItDown d’origine ; un PDF sans texte extrait échoue avec l’erreur explicite `this page has no text layer; OCR is off (Settings > Modules)` sans effectuer de requête réseau. La remise native des images jointes est maintenue tant que l’OCR n’est pas configuré et que le module Documents ne tourne pas ; une fois l’OCR configuré, l’agent reçoit le compagnon Markdown de l’image.

Le point de terminaison doit utiliser une adresse de bouclage, `localhost` ou une adresse IP littérale attribuée à cet hôte du moteur. Les points de terminaison OCR distants sont refusés. Les proxys et redirections sont désactivés. Les identifiants d’URL, chaînes de requête et fragments sont rejetés. Les pannes du point de terminaison, réponses vides et sorties hors limite refusent la conversion avec une erreur explicite. L’entrée et la sortie restent bornées à 64 MiB ; les images rendues sont limitées à 2048 pixels sur leur plus grand côté.

Les conversions locales en CLI empruntent le même chemin : `olivares files convert scan.pdf --ocr-endpoint http://127.0.0.1:10000/v1 --ocr-model Unlimited-OCR-2@sha256:<digest>`. Le point de terminaison doit être local ; l’option de modèle déclare l’instantané provisionné et ne vérifie pas les poids servis. Sans options, l’OCR est désactivé. Les originaux sont préservés dans les deux modes.
