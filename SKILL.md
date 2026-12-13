---
name: managed-confluence
description: Exécuter les opérations Confluence approuvées sur le socket privé du courtier HTTP KIAO.
---

# Confluence · accès contrôlé

Utiliser [scripts/appel.sh](scripts/appel.sh) dans une tâche AI isolée ou un System Script muni du profil R2. Le client lit l’enveloppe JSON sur stdin et appelle le socket indiqué par `KIAO_CHANNEL_SOCKET`. Il renvoie la projection JSON du courtier et quitte avec un code non nul si l’appel échoue.

Depuis le dossier du skill, avec les droits de recette du propriétaire.

```sh
sh scripts/appel.sh < examples/autorise.json
sh scripts/appel.sh < examples/hors-perimetre.json
```

Les lectures lient la page ou le billet à son espace. Les écritures par ID demandent un compte fournisseur dont les droits d’écriture sont limités à l’espace autorisé. Envoyer le corps storage complet et la version suivante après lecture. Le courtier valide le parent, l’espace et chaque lien de pagination de la liste des enfants.

Pour trouver les paramètres et les exemples, lire [le mode d’emploi](references/operations.md). Après un résultat incertain d’une écriture, relire la ressource avant de soumettre une autre mutation.
