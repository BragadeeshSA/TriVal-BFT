"""Draws Fig. 1 of the generic paper. Usage: python make_protocol_figure.py [OUT.png]"""
import sys
import matplotlib; matplotlib.use('Agg')
import matplotlib.pyplot as plt
from matplotlib.patches import FancyBboxPatch, Circle
plt.rcParams.update({'font.family':'sans-serif','font.sans-serif':['Arial','Liberation Sans','DejaVu Sans'],'savefig.dpi':400,'savefig.bbox':'tight'})
B,O,G='#0072B2','#D55E00','#009E73'; ink='#222222'
def box(x,y,w,h,c,f=.08,ls='-',lw=1): ax.add_patch(FancyBboxPatch((x,y),w,h,boxstyle='round,pad=0,rounding_size=1.6',fc=(*matplotlib.colors.to_rgb(c),f),ec=c,lw=lw,ls=ls))
def arr(a,b,c=ink,ls='-'): ax.annotate('',xy=b,xytext=a,arrowprops=dict(arrowstyle='-|>',color=c,lw=1.1,ls=ls,shrinkA=0,shrinkB=0,mutation_scale=8))
def T(x,y,s,z=8,**k): ax.text(x,y,s,fontsize=z,color=k.pop('color',ink),ha=k.pop('ha','center'),va='center',**k)
def draw(path):
    fig,ax=plt.subplots(figsize=(7.4,4.1)); ax.set_xlim(2,124); ax.set_ylim(2,86); ax.axis('off'); globals()['ax']=ax
    T(8,38,'Clients',9)
    for i,(y,n) in enumerate(((55,'Local group 1'),(34,'Local group 2'),(4,'Local group G'))):
        box(22,y,36,17,B); T(40,y+14,n,8,weight='bold')
        for j in range(5): ax.add_patch(Circle((28+j*6,y+9),1.7,fc=B if j==0 else 'white',ec=B,lw=1))
        T(40,y+3.6,'mini-block, local votes',8); arr((14,(40,38,36)[i]),(22,y+8.5))
        arr((58,y+8.5),(88,(48,42.5,36)[i]))
    T(40,27.5,'...',11)
    box(88,27,34,29,O); T(105,51.5,'Global group',9,weight='bold')
    for j in range(6): ax.add_patch(Circle((92.5+j*5,44),1.7,fc=O if j==0 else 'white',ec=O,lw=1))
    T(105,37.5,'acknowledgements,',8); T(105,33.5,'global votes',8)
    T(91,79,'Sent to the global group',8,weight='bold'); T(91,74.5,'strict, certified: header and certificate',8); T(91,70.5,'audited: whole mini-block',8)
    ax.plot([73,73],[68,56.5],c='#888888',lw=.7,ls=':')
    box(88,4,34,13,'#555555',.06); T(105,13,'Large block',8,weight='bold'); T(105,8,'next mini-blocks per group',8)
    arr((105,27),(105,17)); arr((88,8),(58,8),ls='--'); T(73,4.6,'final result',8)
    ax.add_patch(Circle((24,79),1.5,fc='#444444',ec='#444444')); T(27,79,'leader',8,ha='left'); ax.add_patch(Circle((40,79),1.5,fc='white',ec='#444444')); T(43,79,'member',8,ha='left')
    return fig
fig=draw(0); fig.set_size_inches(6.7,4.61); fig.savefig(sys.argv[1] if len(sys.argv)>1 else 'figures/protocol_overview.png')
