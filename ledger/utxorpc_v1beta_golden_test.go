// Copyright 2026 Blink Labs Software
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package ledger_test

// SHA-256 of the deterministic encoding of each UtxorpcV1Beta conversion,
// recorded after the output matched the v1beta form derived from the v1
// conversion.
var utxorpcV1BetaGolden = map[string]string{
	"block/allegra":        "4c70c5cf9e2ceffa9ee8483b8056a15c8f16d91ddbb266e9dffe40b5ed3fa165",
	"block/alonzo":         "5adb377e8195671f6ab0f7ee3e5c369b32a974b0a434daf98f5fa2870c08e24f",
	"block/babbage":        "87db6960d5e569a17774623a33faeb24fe31d532097031fc2a4833823e849936",
	"block/byron":          "5313d1c0196a83e3197c422cdebca63258797eecd3c40d291bfa5a2b4514d747",
	"block/byron-ebb":      "8b2976e428524ced48d609d156737b7df837f269ea8bd3e70e3e273251275ee1",
	"block/conway":         "dcb04b6d3e8897bead37b7f134002a1721a20089f5644402bfda731b4dc11ef0",
	"block/mary":           "b858b7cdef30a0b81094d3a489504093bc48ed030de10264e40fd7bf6be8218c",
	"block/shelley":        "fb22aa08a351760cfcc60778a92794aaa073977602278df6f3b69c9f1d802d08",
	"pparams/allegra":      "fc1370e02e7a5ac689fbd8cc99a6abd701ccd6a341774833cd06a7295e661a30",
	"pparams/alonzo":       "be81a60877c4f3fce6e9eb93aea1cfea166ecbbadb536731d1d7c57f5907981c",
	"pparams/babbage":      "be81a60877c4f3fce6e9eb93aea1cfea166ecbbadb536731d1d7c57f5907981c",
	"pparams/conway":       "2357f8e5f3fa4c0d4b8fdec6c2df50d2ccae9cc04ddaaf482268d4778500d3c1",
	"pparams/dijkstra":     "2357f8e5f3fa4c0d4b8fdec6c2df50d2ccae9cc04ddaaf482268d4778500d3c1",
	"pparams/mary":         "fc1370e02e7a5ac689fbd8cc99a6abd701ccd6a341774833cd06a7295e661a30",
	"pparams/shelley":      "fc1370e02e7a5ac689fbd8cc99a6abd701ccd6a341774833cd06a7295e661a30",
	"tx/allegra":           "e7d024c57977b73b3f2036a451887c7241dd554ca59631ca15da880e65b79d64",
	"tx/alonzo":            "e7d024c57977b73b3f2036a451887c7241dd554ca59631ca15da880e65b79d64",
	"tx/babbage":           "e7d024c57977b73b3f2036a451887c7241dd554ca59631ca15da880e65b79d64",
	"tx/conway":            "e7d024c57977b73b3f2036a451887c7241dd554ca59631ca15da880e65b79d64",
	"tx/dijkstra":          "e7d024c57977b73b3f2036a451887c7241dd554ca59631ca15da880e65b79d64",
	"tx/mary":              "e7d024c57977b73b3f2036a451887c7241dd554ca59631ca15da880e65b79d64",
	"tx/rich-conway":       "a3f6b6b595e6661031e7bba179cc8ed2fb1e9a7e63d8115519a96231bdb6c2cf",
	"tx/rich-conway-value": "a3f6b6b595e6661031e7bba179cc8ed2fb1e9a7e63d8115519a96231bdb6c2cf",
	"tx/rich-dijkstra":     "149f270aa7caceb0855d5966882f9d66ff703fb8266255e468d16cb5e048ab24",
	"tx/shelley":           "e7d024c57977b73b3f2036a451887c7241dd554ca59631ca15da880e65b79d64",
}
