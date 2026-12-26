import test from 'node:test'
import assert from 'node:assert/strict'
import { offerSelection, offerRoutingPath, offerReplayPath, parseOfferRouting, parseOfferReplay,
  parseOfferHits, offerGaps, sampleStats } from '../src/offer-routing.ts'

const id='827687f0-10ac-4fe1-ab2a-845f0c48617b'
const other='cba78805-ac57-4b0a-80ac-e973dfba96c5'
const request='67a45d80-5400-41a9-8d7b-f33f18b98e21'
const empty={ id, public_name:'qa-model', enabled:true, public_visible:false, managed:false,
  protocol:'openai_chat', profile_version:other, as_of:'2026-12-11T09:00:00Z',
  policy:null, offer:null, candidates:[], price:null, samples:[] }

test('selection binds a complete model ID and does not silently fall back from an invalid deep link', () => {
  assert.equal(offerSelection({}), '')
  assert.equal(offerSelection({model_id:id}), id)
  for (const query of [{model_id:'bad'},{model_id:[id,id]},{model_id:id,revision:'1'}]) assert.throws(() => offerSelection(query))
  assert.equal(offerRoutingPath(id), '/platform/models/'+id+'/offer-routing')
  assert.deepEqual(parseOfferHits({items:[{id,public_name:'qa-model'}],more:false}).items,[{id,public_name:'qa-model'}])
  assert.throws(() => parseOfferHits({items:[{id,public_name:'qa-model',secret:'s'}],more:false}))
})

test('an unpublished offer identifies gaps without guessing price or allowing managed routes to be edited', () => {
  const view=parseOfferRouting(empty,id)
  assert.deepEqual(offerGaps(view), ['route','price'])
  const locked=parseOfferRouting({...empty, managed:true},id)
  assert.deepEqual(offerGaps(locked), ['contract','price'])
  for (const malformed of [{id:other},{managed:'false'},{base_url:'hidden'},{candidates:[{}]},{offer:{}},{samples:[{}]}]) {
    assert.throws(() => parseOfferRouting({...empty,...malformed},id))
  }
})

test('sample counts keep confirmed protocol results separate from pending billing and zero attempts', () => {
  assert.deepEqual(sampleStats([
    {status:'succeeded',billing_status:'pending_reconciliation',attempts:['model-a','model-b'],sticky:true,degraded:false},
    {status:'failed',billing_status:'released',attempts:[],sticky:false,degraded:false},
    {status:'accepted',billing_status:'reserved',attempts:['model-a'],sticky:false,degraded:true},
  ]),{succeeded:1, failed:1, pending:1, multi:1, sticky:1, degraded:1, none:1})
})

test('replay is scoped to the original customer, request, model and immutable revision', () => {
  const sample={id:request,tenant_id:other}
  assert.equal(offerReplayPath(id,2,sample),'/platform/models/'+id+'/offer-routing/'+request+'?tenant_id='+other+'&revision=2')
  const payload={...sample,model_id:id,revision:2,steps:[]}
  assert.deepEqual(parseOfferReplay(payload,id,2,sample),[])
  for(const bad of [{revision:3},{id:other},{model_id:other},{tenant_id:id},{steps:[{request_shape:'secret'}]}]) {
    assert.throws(() => parseOfferReplay({...payload,...bad},id,2,sample))
  }
})

test('the active route accepts signed priorities and checks concealed evidence fields at the nested boundary', () => {
  const policy={id:other,revision:1,created_at:empty.as_of,release_intent:'test_only',current_profile:true,
    cost_mode:'manual',unknown_cost:'allow',quality_floor:'',margin_bps:null,scoring:{auto:false,allow_degradation:false},
    stickiness:null,failure_threshold:3,open_ms:30000,half_open_tokens:1,cache_ttl_seconds:0}
  const candidate={id:request,channel:'fixture',channel_id:other,kind:'direct',version_id:id,current:false,
    upstream_model:'upstream',tier:'standard',enabled:true,isolated:false,priority:-9,weight:1,max_inflight:2,
    release:'not_attached',quality:'not_required',score:null,bound:null,samples:null,valid_until:null}
  const parse = row => parseOfferRouting({...empty,policy,candidates:[row]}, id)
  assert.equal(parse(candidate).candidates[0].priority,-9)
  assert.throws(() => parse({...candidate,api_key:'s'}))
  assert.throws(() => parse({...candidate,priority:-2147483649}))
  assert.deepEqual(offerGaps(parse({...candidate,isolated:true})),['price','candidates'])
})

test('a current group price is independent of the default public price', () => {
  const offer = {state:'test_active',price_version_id:other,price_source:'group',price_current:true}
  const view = { ...empty,managed:true,price:{id},offer,policy:{current_profile:true,release_intent:'test_only'},
    candidates:[{enabled:true,isolated:false,quality:'meets_policy'}] }
  assert.deepEqual(offerGaps(view),[])
  assert.deepEqual(offerGaps({...view,offer:{...offer,price_current:false}}),['price_changed'])
})
