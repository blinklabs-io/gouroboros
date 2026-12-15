package core

// The last four message polynomials encode ternary coefficients. The
// membership proof commits to the coefficients of X(X-1)(X+1) at the masks.
func proveMembership(pi *LanesProof, vOut *Hat, pp *lanesParams, m *[192]int64, r, y *[22]Hat, by *[6]Hat, alpha *[6]Hat) {
	t1 := hatB(&pp.B[7], r, 7)
	t2 := hatB(&pp.B[8], r, 8)
	v := hatB(&pp.B[7], y, 7)
	for i := 2; i < 6; i++ {
		ab := hatMul(&alpha[i-2], &by[i])
		abb := hatMul(&ab, &by[i])
		abbb := hatMul(&abb, &by[i])
		for j := range t1 {
			s := m[32*i+j/4]
			t1[j] += 3*QHat - 3*s*abb[j]
			t2[j] += QHat + (3*s*s-1)*ab[j]
			v[j] += abbb[j]
		}
	}
	b8y := hatB(&pp.B[8], y, 8)
	pi.TN[1] = hatAdd(&t1, &b8y)
	hatReduce(&t2)
	hatReduce(&v)
	pi.TN[2], *vOut = t2, v
}

// openMembership reconstructs the prover's cubic opening from the responses.
func openMembership(pi *LanesProof, pp *lanesParams, com *Commitment, c *Hat, z *[22]Hat,
	bz, alpha *[6]Hat) Hat {
	f := hatB(&pp.B[8], z, 8)
	ct := hatMul(c, &pi.TN[2])
	f = hatSub(&f, &ct)
	sum := hatMul(c, &f)
	for i := 2; i < 6; i++ {
		ct = hatMul(c, &com.T[i])
		f = hatSub(&bz[i], &ct)
		plus, minus := hatAdd(&f, c), hatSub(&f, c)
		term := hatMul(&f, &plus)
		term = hatMul(&term, &minus)
		term = hatMul(&alpha[i-2], &term)
		sum = hatAdd(&sum, &term)
	}
	f = hatB(&pp.B[7], z, 7)
	ct = hatMul(c, &pi.TN[1])
	sum = hatAdd(&sum, &f)
	return hatSub(&sum, &ct)
}
