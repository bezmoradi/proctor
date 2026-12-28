#!/bin/sh
. proctor/environments/selfcheck/sim-guards/pay.sh
edited another-method
change pay.yaml '/match.*999/s/method: Charge/method: Refund/'
listed
edited another-service
change pay.yaml '/match.*999/s/pay.v1.Payments/pay.v1.Refunds/'
shown
edited metadata-gone
change pay.yaml 's/X-Region: eu, //'
shown
edited metadata-another-text
change pay.yaml 's/X-Region: eu/X-Region: us/'
shown
edited metadata-another-pattern
change pay.yaml 's/"Bearer .+"/".*"/'
shown
edited metadata-text-the-pattern-refuses
change pay.yaml 's/{ matches: "Bearer .+" }/Basic abc/'
shown
edited message-gone
change pay.yaml 's/, message: { amount.*visa } }/ /'
shown
edited message-field-gone
change pay.yaml 's/, card: { brand: visa }//'
shown
edited message-inner-field-gone
change pay.yaml 's/{ brand: visa }/{}/'
shown
edited message-another-value
change pay.yaml 's/amount_cents: 999/amount_cents: 0/'
shown
edited narrower
change pay.yaml -e 's/{ matches: "Bearer .+" }/Bearer sim/' -e 's/brand: visa/brand: visa, last4: "4242"/' -e 's/method: Charge }/method: Charge, metadata: { x-region: us } }/'
shown
edited same-in-other-words
change pay.yaml -e 's/X-Region/x-region/' -e 's/999/9.99e2/' -e 's/version: 1/version: "1"/' -e 's/X-Key/x-key/'
shown
edited another-id
change pay.yaml 's/id: declined/id: refused/'
shown
edited another-id-and-match
change pay.yaml -e 's/id: declined/id: refused/' -e 's/X-Region: eu, //'
shown
edited ids-swapped
change pay.yaml -e 's/id: declined/id: was/' -e 's/id: charged/id: declined/' -e 's/id: was/id: charged/'
shown
