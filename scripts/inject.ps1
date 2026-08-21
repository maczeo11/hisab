param([string]$Base="http://localhost:8080")
$ErrorActionPreference="SilentlyContinue"
function Post($path,$body){
  $json=$body|ConvertTo-Json -Depth 5
  try{
    $r=Invoke-RestMethod -Uri "$Base$path" -Method Post -Body $json -ContentType "application/json" -ErrorAction Stop
    return @{ok=$true; code=200; body=$r}
  } catch {
    $code=0
    try{ $code=[int]$_.Exception.Response.StatusCode.Value__ } catch{}
    $b=""
    try{ $s=$_.Exception.Response.GetResponseStream(); $reader=New-Object System.IO.StreamReader($s); $b=$reader.ReadToEnd() } catch{ $b=$_.Exception.Message }
    return @{ok=$false; code=$code; body=$b}
  }
}
function GetJson($path){
  try{ return Invoke-RestMethod -Uri "$Base$path" -Method Get -ErrorAction Stop } catch{ return $null }
}

Write-Host "== Hisab fault injection (PG) =="
$results=@()

# clean truncate done outside, but ensure
# Fault 1: duplicate CAPTURED idempotency
Post "/events" @{event_id="E-DUP1"; payment_id="PAY-DUP"; source="GATEWAY"; event_type="INITIATED"; amount=100000; event_time="2026-08-21T10:00:00Z"} | Out-Null
Post "/events" @{event_id="E-DUP2"; payment_id="PAY-DUP"; source="GATEWAY"; event_type="AUTHORIZED"; amount=100000; event_time="2026-08-21T10:00:01Z"} | Out-Null
$r1=Post "/events" @{event_id="E-DUP3"; payment_id="PAY-DUP"; source="GATEWAY"; event_type="CAPTURED"; amount=100000; event_time="2026-08-21T10:00:02Z"}
$r2=Post "/events" @{event_id="E-DUP3"; payment_id="PAY-DUP"; source="GATEWAY"; event_type="CAPTURED"; amount=100000; event_time="2026-08-21T10:00:02Z"}
$t=GetJson "/payments/PAY-DUP/timeline"
$pass1 = ($t.events.Count -eq 3 -and $t.payment.status -eq "CAPTURED" -and $r2.body -match "duplicate_ignored")
Write-Host ("Fault1 duplicate: r1=$($r1.body|ConvertTo-Json -Compress) r2=$($r2.body) events=$($t.events.Count) status=$($t.payment.status) => "+$(if($pass1){"PASS"}else{"FAIL"}))
$results+=@{name="duplicate CAPTURED -> applied once"; pass=$pass1; detail="events=$($t.events.Count) second=duplicate_ignored"}

# Fault 2: missing settlement
Post "/events" @{event_id="E-M1"; payment_id="PAY-MISS"; source="GATEWAY"; event_type="INITIATED"; amount=100000; event_time="2026-08-21T10:01:00Z"} | Out-Null
Post "/events" @{event_id="E-M2"; payment_id="PAY-MISS"; source="GATEWAY"; event_type="AUTHORIZED"; amount=100000; event_time="2026-08-21T10:01:01Z"} | Out-Null
Post "/events" @{event_id="E-M3"; payment_id="PAY-MISS"; source="GATEWAY"; event_type="CAPTURED"; amount=100000; event_time="2026-08-21T10:01:02Z"} | Out-Null
$rec=Post "/reconcile/PAY-MISS" @{}
$ex=(GetJson "/exceptions" | Where-Object { $_.payment_id -eq "PAY-MISS" })
$pass2=($ex -and $ex.type -eq "MISSING_SETTLEMENT" -and $ex.financial_impact -eq 100000 -and $ex.evidence_ids.Count -ge 1)
Write-Host ("Fault2 missing settlement: rec=$($rec.body|ConvertTo-Json -Compress) ex=$($ex|ConvertTo-Json -Depth 4 -Compress) => "+$(if($pass2){"PASS"}else{"FAIL"}))
$results+=@{name="missing settlement -> MISSING_SETTLEMENT ₹100000"; pass=$pass2; detail="impact=$($ex.financial_impact) evidence=$($ex.evidence_ids -join ',')"}

# Fault 3: out-of-order REFUNDED before CAPTURED -> 409
Post "/events" @{event_id="E-O1"; payment_id="PAY-OOO"; source="GATEWAY"; event_type="INITIATED"; amount=100000; event_time="2026-08-21T10:02:00Z"} | Out-Null
$r3=Post "/events" @{event_id="E-O2"; payment_id="PAY-OOO"; source="GATEWAY"; event_type="REFUNDED"; amount=50000; event_time="2026-08-21T10:02:01Z"}
$t3=GetJson "/payments/PAY-OOO/timeline"
$pass3=($r3.code -eq 409 -and $t3.audit[-1].action -eq "invalid_transition")
Write-Host ("Fault3 out-of-order: code=$($r3.code) audit=$($t3.audit[-1].action) => "+$(if($pass3){"PASS"}else{"FAIL"}))
$results+=@{name="out-of-order REFUNDED -> 409 rejected"; pass=$pass3; detail="code=$($r3.code) audit=invalid_transition"}

# Fault 4: provider timeout -> retry safe
Post "/events" @{event_id="E-T1"; payment_id="PAY-TIME"; source="GATEWAY"; event_type="INITIATED"; amount=100000; event_time="2026-08-21T10:03:00Z"} | Out-Null
Post "/events" @{event_id="E-T2"; payment_id="PAY-TIME"; source="GATEWAY"; event_type="AUTHORIZED"; amount=100000; event_time="2026-08-21T10:03:01Z"} | Out-Null
$r4a=Post "/events" @{event_id="E-T3"; payment_id="PAY-TIME"; source="GATEWAY"; event_type="CAPTURED"; amount=100000; event_time="2026-08-21T10:03:02Z"}
$r4b=Post "/events" @{event_id="E-T3"; payment_id="PAY-TIME"; source="GATEWAY"; event_type="CAPTURED"; amount=100000; event_time="2026-08-21T10:03:02Z"}
$t4=GetJson "/payments/PAY-TIME/timeline"
$pass4=($t4.events.Count -eq 3 -and $r4b.body -match "duplicate_ignored")
Write-Host ("Fault4 timeout retry: r4a=$($r4a.body|ConvertTo-Json -Compress) r4b=$($r4b.body) events=$($t4.events.Count) => "+$(if($pass4){"PASS"}else{"FAIL"}))
$results+=@{name="provider timeout -> retry safe"; pass=$pass4; detail="second=duplicate_ignored events=$($t4.events.Count)"}

# Fault 5: conflicting records SUCCESS vs 0 -> AMOUNT_MISMATCH
Post "/events" @{event_id="E-C1"; payment_id="PAY-CONF"; source="GATEWAY"; event_type="INITIATED"; amount=100000; event_time="2026-08-21T10:04:00Z"} | Out-Null
Post "/events" @{event_id="E-C2"; payment_id="PAY-CONF"; source="GATEWAY"; event_type="AUTHORIZED"; amount=100000; event_time="2026-08-21T10:04:01Z"} | Out-Null
Post "/events" @{event_id="E-C3"; payment_id="PAY-CONF"; source="GATEWAY"; event_type="CAPTURED"; amount=100000; event_time="2026-08-21T10:04:02Z"} | Out-Null
Post "/events" @{event_id="E-C4"; payment_id="PAY-CONF"; source="SETTLEMENT"; event_type="SETTLEMENT_PENDING"; amount=100000; event_time="2026-08-21T10:04:03Z"} | Out-Null
Post "/events" @{event_id="E-C5"; payment_id="PAY-CONF"; source="SETTLEMENT"; event_type="SETTLED"; amount=0; event_time="2026-08-21T10:04:04Z"} | Out-Null
$rec5=Post "/reconcile/PAY-CONF" @{}
$ex5=GetJson "/exceptions" | Where-Object { $_.payment_id -eq "PAY-CONF" }
$pass5=($ex5 -and $ex5.type -eq "AMOUNT_MISMATCH" -and $ex5.financial_impact -eq 100000)
$t5=GetJson "/payments/PAY-CONF/timeline"
Write-Host ("Fault5 conflicting: rec=$($rec5.body|ConvertTo-Json -Compress) ex=$($ex5|ConvertTo-Json -Depth 4 -Compress) settlement=$($t5.settlements|ConvertTo-Json -Compress) => "+$(if($pass5){"PASS"}else{"FAIL"}))
$results+=@{name="conflicting records -> AMOUNT_MISMATCH"; pass=$pass5; detail="impact=100000 settlement=0 vs 100000"}

# Investigation checks (use exception_id if available, fallback to payment_id)
$invId = if($ex.exception_id){ $ex.exception_id } else { $ex.payment_id }
$invId2 = if($ex5 -is [array]){ ($ex5 | Where-Object { $_.payment_id -eq "PAY-CONF" } | Select-Object -First 1).exception_id } elseif($ex5.exception_id){ $ex5.exception_id } else { "PAY-CONF" }
if(-not $invId2){ $invId2="PAY-CONF" }
$inv=Post "/exceptions/$invId/investigate" @{}
$inv2=Post "/exceptions/$invId2/investigate" @{}

Write-Host "`n== Summary =="
Write-Host ("{0,-55} {1,-6} {2}" -f "Fault","Result","Detail")
Write-Host ("-"*90)
foreach($r in $results){
  $res=if($r.pass){"PASS"}else{"FAIL"}
  Write-Host ("{0,-55} {1,-6} {2}" -f $r.name,$res,$r.detail)
}
$passed=($results|Where-Object{$_.pass}).Count
Write-Host "`nPassed: $passed/5"
Write-Host "Investigate samples:"
Write-Host " MISSING: $($inv.body|ConvertTo-Json -Depth 5 -Compress)"
Write-Host " MISMATCH: $($inv2.body|ConvertTo-Json -Depth 5 -Compress)"

# exit code for CI
if($passed -eq 5){ exit 0 } else { exit 1 }
