#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/sim-guards/lib.sh
base mail mail.yaml '$.kind: email' <<'Y'
version: 1
redact: { headers: [X-Signature] }
users:
  - name: billing@example.test
    password_env: BILLING_PASSWORD
    addresses: [billing@example.test]
    save_sent: true
    folders: [{ name: Sent, special_use: \Sent }, { name: Archive }]
    messages:
      - { folder: INBOX, from: a@example.test, subject: Invoice, text: pay }
      - { folder: INBOX, from: a@example.test, subject: Invoice, text: pay }
  - name: support
    password_env: SUPPORT_PASSWORD
Y
edited another-password
change mail.yaml 's/BILLING_PASSWORD/SUPPORT_PASSWORD/'
listed
edited another-address
change mail.yaml 's/addresses: .*/addresses: [accounts@example.test]/'
shown
edited sent-mail-not-kept
change mail.yaml '/save_sent/d'
shown
edited folder-gone
change mail.yaml 's/, { name: Archive }//'
shown
edited one-of-two-equal-messages-gone
change mail.yaml '/Invoice/{n;d;}'
shown
edited another-message
change mail.yaml 's/text: pay }/text: paid }/'
shown
edited hides-more
change mail.yaml 's/X-Signature/x-signature, Subject/'
listed
edited hides-less
change mail.yaml '/^redact/d'
shown
edited another-user
change mail.yaml 's/name: support/name: sales/'
shown
edited same-in-other-words
change mail.yaml -e 's/name: billing@example.test/name: Billing@Example.test/' -e 's/X-Signature/x-signature/'
shown
edited unknown-key
change mail.yaml 's/save_sent/keep_sent/'
shown
edited no-name
change mail.yaml 's/- name: support/- name:/'
shown
edited headers-not-a-list
change mail.yaml 's/\[X-Signature\]/X-Signature/'
shown
edited another-version
change mail.yaml 's/version: 1/version: 2/'
shown
edited became-routes
printf 'version: 1\nroutes: [{ id: r, match: { method: GET, path: / } }]\n' >"$folder/mail.yaml"
shown
edited moved-and-changed
change mail.yaml '/save_sent/d'
mv "$folder/mail.yaml" "$folder/post.yaml"
sed 's/mail.yaml/post.yaml/' "$base/proctor/proctor.yaml" >proctor/proctor.yaml
shown
