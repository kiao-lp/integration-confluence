---
document:
  status: DRAFT
  role: DERIVED
  provenance: Matrice M1, contrat fournisseur et recettes du paquet.
---

# Opérations Confluence

Un droit M3 associe le reçu approuvé, l’opération, la ressource **exacte** et la connexion. Le propriétaire fixe les valeurs de chaque paramètre fourni avec `parameterValues`. Utiliser les exemples de formes et de requêtes dans [recette.json](../tests/recette.json), le contrat OpenAPI et [le manifeste](../kiao-broker.json). Les recettes rejouent des requêtes historiques déclarées avec des données locales. Les champs publics sont la projection commune retenue. Chaque candidat illustre des variantes bornées d’usages historiques. Les filtres, formats et champs supplémentaires demandent une révision et une recette dédiées.

Les lectures lient la page ou le billet à son espace. Les écritures par ID demandent un compte fournisseur dont les droits d’écriture sont limités à l’espace autorisé. Envoyer le corps storage complet et la version suivante après lecture. La liste des enfants suit les liens relatifs validés. Les autres listes de la première recette exigent une page complète.

| Opération | Usage M1 | Méthode |
| --- | --- | --- |
| `confluence.content.search` | `search` | GET |
| `confluence.space.list` | `space list` | GET |
| `confluence.space.get` | `space get` | GET |
| `confluence.page.list` | `page list` | GET |
| `confluence.page.get` | `page get` | GET |
| `confluence.page.create` | `page create` | POST |
| `confluence.page.edit` | `page edit` | PUT |
| `confluence.blog.list` | `blog list` | GET |
| `confluence.blog.get` | `blog get` | GET |
| `confluence.blog.create` | `blog create` | POST |
| `confluence.blog.edit` | `blog edit` | PUT |
| `confluence.comment.list` | `comment list` | GET |
| `confluence.comment.get` | `comment get` | GET |
| `confluence.comment.create` | `comment create` | POST |
| `confluence.comment.edit` | `comment edit` | PUT |
| `confluence.label.list` | `label list` | GET |
| `confluence.label.add` | `label add` | POST |
| `confluence.attachment.list` | `attachment list` | GET |
| `confluence.attachment.get` | `attachment get` | GET |
| `confluence.folder.get` | `api GET /wiki/api/v2/folders/{id}` | GET |
| `confluence.page.versions` | `api GET /wiki/api/v2/pages/{id}/versions` | GET |
| `confluence.task.update` | `api PUT /wiki/api/v2/tasks/{id}` | PUT |

## Opérations du lot A reprises avec R2

Les enfants sont vérifiés dans l’espace et sous le parent avant chaque page de la liste. Le commentaire inline exige la version et une sélection unique dans un paragraphe storage. Une mise à jour du fournisseur peut intervenir entre le contrôle et le POST si l’API ne prévoit pas de précondition atomique. La lecture de propriété couvre la clé `settings` et son champ public `enabled`.

| Opération | Usage M1 | Route |
| --- | --- | --- |
| `confluence.page.children` | `page children` | `GET /wiki/api/v2/pages/{id}/direct-children` |
| `confluence.label.remove` | `label remove` | `DELETE /wiki/rest/api/content/{id}/label` |
| `confluence.comment.create_inline` | `création inline avec ancre sur la version lue` | `POST /wiki/api/v2/inline-comments` |
| `confluence.content.property.get` | `propriétés de contenu (référence opérations)` | `GET /wiki/api/v2/pages/{id}/properties` |

[API fournisseur](https://developer.atlassian.com/cloud/confluence/rest/v2/)

## Rejouer la recette

Lancer `tests/verify.sh REPERTOIRE_WORKER_R2 SKILL_HISTORIQUE` depuis ce dépôt ou son clone. Le worker de référence est au commit `dd0cce7dabc31193c5b4753b81f69431abf61b8c`. Le dossier du skill historique désigne sa révision épinglée dans la fiche A. Les tests rejouent les requêtes via les clients historiques vers des services TLS locaux et passent les nouveaux contrats par le socket R2. Les mutations sont comptées et suivies d’une relecture sur le témoin.

Définir `KIAO_TEST_BROKER_IMAGE` avec le digest de l’image de recette pour jouer aussi les exemples autorisé et refusé dans Codex et dans un System Script isolés. L’inférence de la carte AI utilise un témoin local. Lancer `tests/verify-apm.sh "$(pwd)" "$(command -v apm)"` avec APM 0.39.1 pour vérifier l’installation indépendante.
