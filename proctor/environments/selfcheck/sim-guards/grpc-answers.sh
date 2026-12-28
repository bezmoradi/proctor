#!/bin/sh
. proctor/environments/selfcheck/sim-guards/pay.sh
edited another-code
change pay.yaml 's/FAILED_PRECONDITION/UNAVAILABLE/'
shown
edited message-instead-of-status
change pay.yaml 's/status: { code.*declined }/message: {}/'
shown
edited another-field
change pay.yaml -e 's/units: 15/units: 0/' -e 's/, delay: 50ms//'
shown
edited fewer-messages
change pay.yaml 's/{ state: PENDING }, //'
shown
edited null-became-empty
change "../../../../base/$folder/pay.yaml" 's/units: 15/units: 15, note: null/'
change pay.yaml 's/units: 15/units: 15, note: {}/'
shown
edited hides-more
change pay.yaml -e 's/X-Key/X-Key, Authorization/' -e 's/card.cvc/card/'
shown
edited hides-less
change pay.yaml '/^redact/d'
shown
edited another-proto
change pay.yaml 's/money.proto/coins.proto/'
mv "$folder/money.proto" "$folder/coins.proto"
shown
edited proto-edited
echo 'message Money { string currency = 1; }' >>"$folder/money.proto"
shown
